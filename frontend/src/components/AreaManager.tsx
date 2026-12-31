/**
 * Renders area manager UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { memo, useCallback, useEffect, useId, useRef, useState } from 'react';
import {
  createArea,
  createCanvasMapArea,
  deleteArea,
  deleteCanvasMapArea,
  fetchAreas,
  fetchDevices,
  updateArea,
  updateCanvasMapArea,
  updateCanvasMapDeviceAreas,
  updateDevice,
} from '../api/client';
import { adaptAreaColor, useTheme } from '../contexts/ThemeContext';
import type { Area, Device } from '../types/api';
import { validateRequired } from '../utils/validation';
import { MaterialIcon } from './MaterialIcon';
import {
  BUILTIN_DASHBOARD_UIDS,
  type MonitoringAccess,
  type MonitoringDrilldownInput,
} from './monitoring/drilldown';
import { StatusGlyph } from './ui';

const defaultAreaColor = '#00E676';

const inputClass =
  'w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg placeholder-on-bg-muted focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none';
const labelClass = 'text-xs font-medium uppercase tracking-widest text-on-bg-secondary';
const areaActionButtonClass =
  'inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-transparent text-on-bg-secondary transition-colors hover:border-outline-subtle hover:bg-surface-container hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg';

function normalizeAreaColor(color: string): string {
  const trimmed = color.trim();
  if (/^#[0-9a-fA-F]{6}$/.test(trimmed)) {
    return trimmed.toUpperCase();
  }
  return defaultAreaColor;
}

// --- AreaForm child component ---

interface AreaFormProps {
  initial: { name: string; description: string; color: string };
  onSave: (form: { name: string; description: string; color: string }) => Promise<void>;
  onCancel: () => void;
  saveLabel: string;
}

function AreaForm({ initial, onSave, onCancel, saveLabel }: AreaFormProps) {
  const [form, setForm] = useState(() => ({
    ...initial,
    color: normalizeAreaColor(initial.color),
  }));
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const submittingRef = useRef(false);
  const nameId = useId();
  const descriptionId = useId();
  const colorId = useId();
  const selectedColor = normalizeAreaColor(form.color);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (loading || submittingRef.current) return;

    const nameError = validateRequired(form.name, 'Area name');
    if (nameError) {
      setError(nameError);
      return;
    }

    submittingRef.current = true;
    setError(null);
    setLoading(true);
    try {
      await onSave({ ...form, color: selectedColor });
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save area.');
    } finally {
      submittingRef.current = false;
      setLoading(false);
    }
  }

  return (
    <form
      noValidate
      onSubmit={(e) => {
        void handleSubmit(e);
      }}
      className="space-y-3"
    >
      <div className="space-y-1">
        <label htmlFor={nameId} className={labelClass}>
          Name <span className="text-status-down">*</span>
        </label>
        <input
          id={nameId}
          type="text"
          value={form.name}
          onChange={(e) => {
            setForm((f) => ({ ...f, name: e.target.value }));
            if (error) setError(null);
          }}
          placeholder="e.g. Backbone Core"
          className={inputClass}
        />
      </div>

      <div className="space-y-1">
        <label htmlFor={descriptionId} className={labelClass}>
          Description
        </label>
        <input
          id={descriptionId}
          type="text"
          value={form.description}
          onChange={(e) => setForm((f) => ({ ...f, description: e.target.value }))}
          placeholder="Optional description"
          className={inputClass}
        />
      </div>

      <div className="space-y-1">
        <label htmlFor={colorId} className={labelClass}>
          Color
        </label>
        <div className="flex items-center gap-2">
          <label className="flex items-center gap-2 rounded-lg border border-outline-subtle bg-elevated px-2 py-1">
            <span className="sr-only">Custom color</span>
            <input
              id={colorId}
              type="color"
              aria-label="Custom color"
              value={selectedColor}
              onChange={(e) =>
                setForm((current) => ({
                  ...current,
                  color: normalizeAreaColor(e.target.value),
                }))
              }
              className="h-6 w-8 cursor-pointer border-0 bg-transparent p-0"
            />
            <span className="font-mono text-xs text-on-bg-secondary">{selectedColor}</span>
          </label>
        </div>
      </div>

      {error && (
        <p
          role="alert"
          className="rounded-lg border border-status-down/30 bg-status-down/10 px-3 py-2 text-xs text-status-down"
        >
          {error}
        </p>
      )}

      <div className="flex gap-2">
        <button
          type="button"
          onClick={onCancel}
          className="flex-1 rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg hover:bg-surface-high"
        >
          Cancel
        </button>
        <button
          type="submit"
          disabled={loading}
          className="flex-1 rounded-lg bg-primary px-3 py-2 text-sm font-medium text-on-primary hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-50"
        >
          {loading ? 'Saving...' : saveLabel}
        </button>
      </div>
    </form>
  );
}

// --- AreaManager main component ---

interface AreaManagerProps {
  onAreasChange?: () => void | Promise<void>;
  mapContext?: { mapId: string; mapName: string };
  areas?: Area[];
  devices?: Device[];
  title?: string;
  titleId?: string;
  areaMetrics?: Record<
    string,
    {
      healthLabel: string;
      activeLinkCount: number;
      degradedDeviceCount: number;
      degradedLinkCount: number;
    }
  >;
  onOpenArea?: (areaId: string) => void;
  onCreateMapFromArea?: (area: Area) => void;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
  monitoringAccess?: MonitoringAccess;
}

/** Renders the AreaManager component within the UI component boundary. */
export const AreaManager = memo(function AreaManager({
  onAreasChange,
  mapContext,
  areas: providedAreas,
  devices: providedDevices,
  title = 'Areas',
  titleId,
  areaMetrics,
  onOpenArea,
  onCreateMapFromArea,
  onOpenMonitoring,
  monitoringAccess,
}: AreaManagerProps) {
  const { resolvedTheme } = useTheme();
  const mapScoped = Boolean(mapContext);
  const externallyProvided =
    mapScoped || (providedAreas !== undefined && providedDevices !== undefined);
  const [loadedAreas, setLoadedAreas] = useState<Area[]>([]);
  const [loadedDevices, setLoadedDevices] = useState<Device[]>([]);
  const [loading, setLoading] = useState(!externallyProvided);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [mode, setMode] = useState<'list' | 'create' | 'edit'>('list');
  const [editing, setEditing] = useState<Area | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [mutatingDeviceIds, setMutatingDeviceIds] = useState<Set<string>>(() => new Set());
  const mountedRef = useRef(false);
  const requestSeqRef = useRef(0);
  const deletingIdRef = useRef<string | null>(null);
  const mutatingDeviceIdsRef = useRef<Set<string>>(new Set());

  const areas = providedAreas ?? loadedAreas;
  const allDevices = providedDevices ?? loadedDevices;

  const load = useCallback(async () => {
    if (externallyProvided) {
      setLoading(false);
      setLoadError(null);
      return;
    }
    const seq = ++requestSeqRef.current;
    setLoading(true);
    setLoadError(null);
    try {
      const [areasData, devicesData] = await Promise.all([fetchAreas(), fetchDevices()]);
      if (!mountedRef.current || seq !== requestSeqRef.current) return;
      setLoadedAreas(areasData);
      setLoadedDevices(devicesData);
    } catch (err) {
      if (!mountedRef.current || seq !== requestSeqRef.current) return;
      setLoadError(
        err instanceof Error && err.message.trim() ? err.message : 'Failed to load areas.',
      );
    } finally {
      if (mountedRef.current && seq === requestSeqRef.current) {
        setLoading(false);
      }
    }
  }, [externallyProvided]);

  useEffect(() => {
    mountedRef.current = true;
    void load();
    return () => {
      mountedRef.current = false;
      requestSeqRef.current += 1;
    };
  }, [load]);

  useEffect(() => {
    setMode('list');
    setEditing(null);
    setConfirmDeleteId(null);
    setActionError(null);
  }, [mapContext?.mapId]);

  async function refreshAreas() {
    if (externallyProvided) {
      await onAreasChange?.();
      return;
    }
    await load();
    await onAreasChange?.();
  }

  async function handleCreate(form: { name: string; description: string; color: string }) {
    const payload = {
      name: form.name.trim(),
      description: form.description.trim(),
      color: normalizeAreaColor(form.color),
    };
    if (mapContext) {
      await createCanvasMapArea(mapContext.mapId, payload);
    } else {
      await createArea(payload);
    }
    if (!mountedRef.current) return;
    setMode('list');
    setActionError(null);
    await refreshAreas();
  }

  async function handleUpdate(form: { name: string; description: string; color: string }) {
    if (!editing) return;
    const payload = {
      name: form.name.trim(),
      description: form.description.trim(),
      color: normalizeAreaColor(form.color),
    };
    if (mapContext) {
      await updateCanvasMapArea(mapContext.mapId, editing.id, payload);
    } else {
      await updateArea(editing.id, payload);
    }
    if (!mountedRef.current) return;
    setMode('list');
    setEditing(null);
    setActionError(null);
    await refreshAreas();
  }

  async function handleDelete(id: string) {
    if (deletingIdRef.current !== null) return;
    deletingIdRef.current = id;
    setDeletingId(id);
    setActionError(null);
    try {
      if (mapContext) {
        await deleteCanvasMapArea(mapContext.mapId, id);
      } else {
        await deleteArea(id);
      }
      if (!mountedRef.current) return;
      setConfirmDeleteId(null);
      await refreshAreas();
    } catch (err) {
      if (!mountedRef.current) return;
      setActionError(
        err instanceof Error && err.message.trim() ? err.message : 'Failed to delete area.',
      );
    } finally {
      deletingIdRef.current = null;
      if (mountedRef.current) {
        setDeletingId(null);
      }
    }
  }

  async function handleRemoveDevice(deviceId: string) {
    if (!editing || mutatingDeviceIdsRef.current.has(deviceId)) return;
    mutatingDeviceIdsRef.current.add(deviceId);
    setMutatingDeviceIds(new Set(mutatingDeviceIdsRef.current));
    setActionError(null);
    try {
      const device = allDevices.find((d) => d.id === deviceId);
      const newIds = (device?.area_ids ?? []).filter((id) => id !== editing.id);
      if (mapContext) {
        await updateCanvasMapDeviceAreas(mapContext.mapId, {
          device_ids: [deviceId],
          area_ids: newIds,
        });
      } else {
        await updateDevice(deviceId, { area_ids: newIds });
      }
      if (!mountedRef.current) return;
      await refreshAreas();
    } catch (err) {
      if (!mountedRef.current) return;
      setActionError(
        err instanceof Error && err.message.trim()
          ? err.message
          : 'Failed to remove device from area.',
      );
    } finally {
      mutatingDeviceIdsRef.current.delete(deviceId);
      if (mountedRef.current) {
        setMutatingDeviceIds(new Set(mutatingDeviceIdsRef.current));
      }
    }
  }

  async function handleAssignDevice(deviceId: string) {
    if (!editing || mutatingDeviceIdsRef.current.has(deviceId)) return;
    mutatingDeviceIdsRef.current.add(deviceId);
    setMutatingDeviceIds(new Set(mutatingDeviceIdsRef.current));
    setActionError(null);
    try {
      const device = allDevices.find((d) => d.id === deviceId);
      const newIds = Array.from(new Set([...(device?.area_ids ?? []), editing.id]));
      if (mapContext) {
        await updateCanvasMapDeviceAreas(mapContext.mapId, {
          device_ids: [deviceId],
          area_ids: newIds,
        });
      } else {
        await updateDevice(deviceId, { area_ids: newIds });
      }
      if (!mountedRef.current) return;
      await refreshAreas();
    } catch (err) {
      if (!mountedRef.current) return;
      setActionError(
        err instanceof Error && err.message.trim()
          ? err.message
          : 'Failed to assign device to area.',
      );
    } finally {
      mutatingDeviceIdsRef.current.delete(deviceId);
      if (mountedRef.current) {
        setMutatingDeviceIds(new Set(mutatingDeviceIdsRef.current));
      }
    }
  }

  // --- Create mode ---
  if (mode === 'create') {
    return (
      <div className="space-y-3">
        <div className="flex items-center gap-2">
          <button
            type="button"
            aria-label="Back to areas"
            onClick={() => setMode('list')}
            className="text-on-bg-secondary hover:text-on-bg"
          >
            <svg
              aria-hidden="true"
              className="w-4 h-4"
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
            >
              <path
                strokeLinecap="round"
                strokeLinejoin="round"
                strokeWidth={2}
                d="M15 19l-7-7 7-7"
              />
            </svg>
          </button>
          <p className={labelClass}>New Area</p>
        </div>
        <AreaForm
          initial={{ name: '', description: '', color: '#00E676' }}
          onSave={handleCreate}
          onCancel={() => setMode('list')}
          saveLabel="Create Area"
        />
      </div>
    );
  }

  // --- Edit mode ---
  if (mode === 'edit' && editing) {
    const assignedDevices = allDevices.filter((d) => d.area_ids?.includes(editing.id));
    const unassignedDevices = allDevices.filter((d) => !d.area_ids?.includes(editing.id));

    return (
      <div className="space-y-3">
        <div className="flex items-center gap-2">
          <button
            type="button"
            aria-label="Back to areas"
            onClick={() => {
              setMode('list');
              setEditing(null);
              setActionError(null);
            }}
            className="text-on-bg-secondary hover:text-on-bg"
          >
            <svg
              aria-hidden="true"
              className="w-4 h-4"
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
            >
              <path
                strokeLinecap="round"
                strokeLinejoin="round"
                strokeWidth={2}
                d="M15 19l-7-7 7-7"
              />
            </svg>
          </button>
          <p className={labelClass}>Edit Area</p>
        </div>
        <AreaForm
          key={editing.id}
          initial={{
            name: editing.name,
            description: editing.description,
            color: normalizeAreaColor(editing.color),
          }}
          onSave={handleUpdate}
          onCancel={() => {
            setMode('list');
            setEditing(null);
            setActionError(null);
          }}
          saveLabel="Save Changes"
        />

        {/* Assigned Devices section */}
        <div className="space-y-2 pt-2">
          <p className={labelClass}>Assigned Devices ({assignedDevices.length})</p>
          {actionError && (
            <p
              role="alert"
              className="rounded-lg border border-status-down-border bg-status-down-bg px-3 py-2 text-xs text-status-down"
            >
              {actionError}
            </p>
          )}
          {assignedDevices.length === 0 && (
            <p className="text-xs text-on-bg-secondary">No devices assigned to this area.</p>
          )}
          {assignedDevices.map((d) => {
            const isBusy = mutatingDeviceIds.has(d.id);
            return (
              <div
                key={d.id}
                className="flex items-center justify-between rounded-lg border border-outline-subtle bg-elevated p-2"
              >
                <span className="text-sm text-on-bg truncate">{d.hostname || d.ip}</span>
                <button
                  type="button"
                  disabled={isBusy}
                  onClick={() => {
                    void handleRemoveDevice(d.id);
                  }}
                  className="p-1 text-on-bg-secondary hover:text-status-down rounded shrink-0 disabled:opacity-40"
                  title="Remove from area"
                  aria-label={`Remove device ${d.hostname || d.ip} from area`}
                >
                  <svg
                    aria-hidden="true"
                    className="w-3.5 h-3.5"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                  >
                    <path
                      strokeLinecap="round"
                      strokeLinejoin="round"
                      strokeWidth={2}
                      d="M6 18L18 6M6 6l12 12"
                    />
                  </svg>
                </button>
              </div>
            );
          })}

          {/* Add device dropdown */}
          {unassignedDevices.length > 0 && (
            <select
              aria-label="Add device to area"
              value=""
              onChange={(e) => {
                if (e.target.value) {
                  void handleAssignDevice(e.target.value);
                }
              }}
              className="w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg focus:border-primary focus:outline-none"
            >
              <option value="" disabled>
                Add device to area...
              </option>
              {unassignedDevices.map((d) => (
                <option key={d.id} value={d.id} disabled={mutatingDeviceIds.has(d.id)}>
                  {d.hostname || d.ip}
                </option>
              ))}
            </select>
          )}
        </div>
      </div>
    );
  }

  // --- List mode ---
  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between">
        {titleId ? (
          <h3 id={titleId} className="text-base font-semibold text-on-bg">
            {title}
          </h3>
        ) : (
          <p className={labelClass}>{title}</p>
        )}
        <button
          type="button"
          onClick={() => {
            setActionError(null);
            setMode('create');
          }}
          className="inline-flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md border border-outline bg-surface px-3 text-xs font-medium text-on-bg transition-colors hover:border-outline-strong hover:bg-surface-container-high"
        >
          <svg
            aria-hidden="true"
            className="w-3.5 h-3.5"
            fill="none"
            viewBox="0 0 24 24"
            stroke="currentColor"
          >
            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 4v16m8-8H4" />
          </svg>
          New area
        </button>
      </div>

      {actionError && (
        <p
          role="alert"
          className="rounded-lg border border-status-down/30 bg-status-down/10 px-3 py-2 text-xs text-status-down"
        >
          {actionError}
        </p>
      )}

      {loading && <p className="text-xs text-on-bg-secondary">Loading areas...</p>}

      {!loading && loadError && (
        <div
          role="alert"
          className="flex items-center justify-between gap-2 rounded-lg border border-status-down-border bg-status-down-bg px-3 py-2 text-xs text-status-down"
        >
          <span>{loadError}</span>
          <button
            type="button"
            onClick={() => {
              void load();
            }}
            className="shrink-0 rounded border border-status-down/40 px-2 py-0.5 text-xs font-medium text-status-down hover:bg-status-down/10"
          >
            Retry
          </button>
        </div>
      )}

      {!loading && !loadError && areas.length === 0 && (
        <p className="text-xs text-on-bg-secondary">No areas yet. Create one to group devices.</p>
      )}

      {!loading &&
        !loadError &&
        areas.map((area) => {
          const metrics = areaMetrics?.[area.id];
          const needsAttention =
            metrics !== undefined &&
            (metrics.degradedDeviceCount > 0 || metrics.degradedLinkCount > 0);
          const isDeleting = deletingId === area.id;

          return (
            <div
              key={area.id}
              className="space-y-3 rounded-xl border border-outline bg-surface p-3.5"
            >
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span
                      aria-hidden="true"
                      className="inline-block h-2.5 w-2.5 shrink-0 rounded-[2px]"
                      style={{ backgroundColor: adaptAreaColor(area.color, resolvedTheme) }}
                    />
                    <p className="truncate text-sm font-semibold text-on-bg">{area.name}</p>
                  </div>
                  {area.description && (
                    <p className="ml-[18px] mt-0.5 truncate text-xs text-on-bg-secondary">
                      {area.description}
                    </p>
                  )}
                  <dl className="ml-[18px] mt-3 grid grid-cols-3 gap-2 text-xs">
                    {metrics && (
                      <div>
                        <dt className="text-on-bg-secondary">Health</dt>
                        <dd
                          className={`mt-0.5 inline-flex items-center gap-1.5 font-medium ${
                            needsAttention ? 'text-critical' : 'text-status-up'
                          }`}
                        >
                          <StatusGlyph status={needsAttention ? 'down' : 'ok'} size={9} />
                          <span>{metrics.healthLabel}</span>
                        </dd>
                      </div>
                    )}
                    <div>
                      <dt className="text-on-bg-secondary">Devices</dt>
                      <dd className="font-mono text-sm text-on-bg">
                        {area.device_count}{' '}
                        <span className="font-sans text-xs text-on-bg-secondary">
                          {area.device_count === 1 ? 'device' : 'devices'}
                        </span>
                      </dd>
                    </div>
                    {metrics && (
                      <div>
                        <dt className="text-on-bg-secondary">Links</dt>
                        <dd className="font-mono text-sm text-on-bg">{metrics.activeLinkCount}</dd>
                      </div>
                    )}
                  </dl>
                  <p className="sr-only">
                    {area.device_count} {area.device_count === 1 ? 'device' : 'devices'}
                  </p>
                </div>
                <div className="flex items-center gap-1 shrink-0">
                  {onOpenArea && (
                    <button
                      type="button"
                      onClick={() => onOpenArea(area.id)}
                      className={areaActionButtonClass}
                      title="Open area"
                      aria-label={`Open area ${area.name}`}
                    >
                      <MaterialIcon name="hub" size={16} />
                    </button>
                  )}
                  {onOpenMonitoring && (monitoringAccess?.metrics ?? true) && (
                    <button
                      type="button"
                      onClick={() => {
                        onOpenMonitoring({
                          tab: 'dashboards',
                          dashboardUid: BUILTIN_DASHBOARD_UIDS.FLEET_OVERVIEW,
                          areaId: area.id,
                        });
                      }}
                      className={areaActionButtonClass}
                      title="Open Dashboard"
                      aria-label={`Open dashboard for area ${area.name}`}
                    >
                      <MaterialIcon name="grid_4x4" size={16} />
                    </button>
                  )}
                  {onOpenMonitoring && (monitoringAccess?.metrics ?? true) && (
                    <button
                      type="button"
                      onClick={() => {
                        const deviceIds = allDevices
                          .filter((d) => d.area_ids?.includes(area.id))
                          .map((d) => d.id);
                        onOpenMonitoring({
                          tab: 'metrics',
                          areaId: area.id,
                          deviceIds: deviceIds.length > 0 ? deviceIds : undefined,
                        });
                      }}
                      className={areaActionButtonClass}
                      title="View metrics"
                      aria-label={`View metrics for area ${area.name}`}
                    >
                      <MaterialIcon name="speed" size={16} />
                    </button>
                  )}
                  {onOpenMonitoring && (monitoringAccess?.logs ?? true) && (
                    <button
                      type="button"
                      onClick={() => {
                        onOpenMonitoring({
                          tab: 'logs',
                          areaId: area.id,
                        });
                      }}
                      className={areaActionButtonClass}
                      title="View logs"
                      aria-label={`View logs for area ${area.name}`}
                    >
                      <MaterialIcon name="description" size={16} />
                    </button>
                  )}
                  {onCreateMapFromArea && (
                    <button
                      type="button"
                      onClick={() => onCreateMapFromArea(area)}
                      className={areaActionButtonClass}
                      title="Create map from area"
                      aria-label={`Create map from area ${area.name}`}
                    >
                      <MaterialIcon name="add_location_alt" size={16} />
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => {
                      setActionError(null);
                      setEditing(area);
                      setMode('edit');
                    }}
                    className={areaActionButtonClass}
                    title="Edit area"
                    aria-label={`Edit area ${area.name}`}
                  >
                    <MaterialIcon name="edit" size={16} />
                  </button>
                  <button
                    type="button"
                    disabled={deletingId !== null}
                    onClick={() => {
                      setActionError(null);
                      setConfirmDeleteId(area.id);
                    }}
                    className={`${areaActionButtonClass} hover:text-status-down disabled:opacity-50`}
                    title="Delete area"
                    aria-label={`Delete area ${area.name}`}
                  >
                    <MaterialIcon name="delete" size={16} />
                  </button>
                </div>
              </div>

              {confirmDeleteId === area.id && (
                <div className="mt-2 rounded-lg border border-status-down/30 bg-status-down/10 p-2 space-y-2">
                  <p className="text-xs text-status-down">
                    Delete this area? {area.device_count}{' '}
                    {area.device_count === 1 ? 'device' : 'devices'} will be unassigned.
                  </p>
                  <div className="flex gap-2">
                    <button
                      type="button"
                      disabled={isDeleting}
                      onClick={() => setConfirmDeleteId(null)}
                      className="flex-1 rounded border border-outline-subtle bg-elevated px-2 py-1 text-xs text-on-bg hover:bg-surface-high disabled:opacity-50"
                    >
                      Cancel
                    </button>
                    <button
                      type="button"
                      disabled={isDeleting}
                      onClick={() => {
                        void handleDelete(area.id);
                      }}
                      className="flex-1 rounded bg-status-down px-2 py-1 text-xs font-medium text-white hover:opacity-90 disabled:opacity-50"
                    >
                      {isDeleting ? 'Deleting...' : 'Delete'}
                    </button>
                  </div>
                </div>
              )}
            </div>
          );
        })}
    </div>
  );
});
