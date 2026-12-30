/**
 * Renders add device panel UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import {
  addDeviceToCanvasMap,
  assignCredentialProfile,
  checkPrometheusHealth,
  createDevice,
  fetchAreas,
  fetchCredentialProfiles,
  fetchDevices,
  fetchSNMPProfiles,
  revealSNMPProfile,
  setWinBoxProfile,
  updateCanvasMapDeviceAreas,
  updateCanvasMapDeviceVisualColor,
} from '../api/client';
import { ServerError, ValidationError } from '../api/errors';
import type {
  Area,
  CredentialProfile,
  Device,
  SNMPProfile,
  TopologyDiscoveryMode,
} from '../types/api';
import { createAsyncStaleGuard } from '../utils/asyncStaleGuard';
import {
  formatTopologyDiscoveryMode,
  TOPOLOGY_DISCOVERY_MODE_OPTIONS,
} from '../utils/topologyDiscovery';
import {
  MAX_STRING_LENGTH,
  validateIPOrHostname,
  validateMaxLength,
  validateRequired,
} from '../utils/validation';
import {
  AdditionalAddressesEditor,
  validateAdditionalAddressRows,
} from './forms/AdditionalAddressesEditor';
import { AreaMultiSelect } from './forms/AreaMultiSelect';
import {
  applySNMPProfile,
  createAddDeviceFormModel,
  type DeviceFormModel,
  defaultVirtualNodeColor,
  formatPrometheusOptionLabel,
  normalizeVirtualNodeColor,
  resetDeviceFormMode,
} from './forms/deviceFormModels';
import { buildCreateDevicePayload, validateProbePorts } from './forms/deviceFormSubmitters';
import { SnmpCredentialsFields } from './forms/SnmpCredentialsFields';
import { VendorSelect } from './forms/VendorSelect';
import { MaterialIcon } from './MaterialIcon';

interface AddDevicePanelProps {
  onDeviceAdded: (deviceId: string) => void;
  areas?: Area[];
  devices?: Device[];
  mapContext?: {
    mapId: string;
  };
}

type MetricsMode = 'snmp' | 'prometheus' | 'prometheus_snmp_fallback';
type DuplicateDeviceAddResult =
  | { status: 'not-handled' }
  | { status: 'added'; deviceId: string }
  | { status: 'error' };

function normalizeDeviceLookupValue(value: string | undefined): string {
  return (value ?? '').trim().toLowerCase();
}

function deviceAddressLookupValues(device: Device): string[] {
  return [device.ip, ...(device.addresses ?? []).map((address) => address.address)]
    .map(normalizeDeviceLookupValue)
    .filter(Boolean);
}

function duplicateMapDeviceAddressMessage(address: string): string {
  const trimmed = address.trim();
  return trimmed
    ? `a device with IP/host "${trimmed}" already exists in this map`
    : 'a device with that address already exists in this map';
}

function isDuplicateDeviceValidationError(err: unknown): err is ValidationError {
  return err instanceof ValidationError && /device.*already exists/i.test(err.message);
}

function formatSubmitError(err: unknown, fallback: string): string {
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

/** Renders the AddDevicePanel component within the UI component boundary. */
export function AddDevicePanel({
  onDeviceAdded,
  areas: providedAreas,
  devices = [],
  mapContext,
}: AddDevicePanelProps) {
  const [form, setForm] = useState(createAddDeviceFormModel);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Prometheus availability (null = checking, boolean = resolved)
  const [prometheusAvailable, setPrometheusAvailable] = useState<boolean | null>(null);

  // Profiles & credential selection (combined to keep state updates pure under StrictMode)
  const [profiles, setProfiles] = useState<SNMPProfile[]>([]);
  const [credentialProfiles, setCredentialProfiles] = useState<CredentialProfile[]>([]);
  const [credentialSelection, setCredentialSelection] = useState<{
    selectedIds: string[];
    winboxId: string;
  }>({ selectedIds: [], winboxId: '' });

  // Areas
  const [loadedAreas, setLoadedAreas] = useState<Area[]>([]);

  // Field-level validation errors
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});

  const mountedRef = useRef(true);
  const isVirtualRef = useRef(false);
  const applyProfileGenerationRef = useRef(0);
  const inFlightSubmitRef = useRef(false);

  // Tracks partial-failure progress so retries resume from the already-created device instead of re-creating.
  const createdDeviceIdRef = useRef<string | null>(null);
  const assignedCredentialIdsRef = useRef<Set<string>>(new Set());
  const winboxAssignedRef = useRef<string | null>(null);
  const addedToMapRef = useRef(false);

  const isVirtual = form.mode === 'virtual';
  const isV3 = form.snmp.version === '3';
  const usesPrometheus =
    form.metricsMode === 'prometheus' || form.metricsMode === 'prometheus_snmp_fallback';
  const usesSNMP = form.metricsMode === 'snmp' || form.metricsMode === 'prometheus_snmp_fallback';
  const areas = providedAreas ?? loadedAreas;
  const prometheusDisabled = prometheusAvailable !== true;

  useLayoutEffect(() => {
    isVirtualRef.current = isVirtual;
  }, [isVirtual]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      applyProfileGenerationRef.current += 1;
      inFlightSubmitRef.current = false;
    };
  }, []);

  const mapId = mapContext?.mapId ?? null;
  useEffect(() => {
    addedToMapRef.current = false;
  }, [mapId]);

  function resetPartialSubmitProgress() {
    createdDeviceIdRef.current = null;
    assignedCredentialIdsRef.current.clear();
    winboxAssignedRef.current = null;
    addedToMapRef.current = false;
  }

  function updateForm(update: Partial<DeviceFormModel>) {
    if (
      'hostname' in update ||
      'ip' in update ||
      (isVirtualRef.current && 'displayName' in update)
    ) {
      resetPartialSubmitProgress();
    }
    setForm((current) => ({ ...current, ...update }));
  }

  function updateSnmp(update: Partial<DeviceFormModel['snmp']>) {
    setForm((current) => ({
      ...current,
      snmp: { ...current.snmp, ...update },
    }));
  }

  function updatePrometheus(update: Partial<DeviceFormModel['prometheus']>) {
    setForm((current) => ({
      ...current,
      prometheus: { ...current.prometheus, ...update },
    }));
  }

  function updateVirtual(update: Partial<DeviceFormModel['virtual']>) {
    setForm((current) => ({
      ...current,
      virtual: { ...current.virtual, ...update },
    }));
  }

  function setFieldError(field: string, err: string | null) {
    setFieldErrors((prev) => {
      if (err) return { ...prev, [field]: err };
      if (!(field in prev)) return prev;
      const next = { ...prev };
      delete next[field];
      return next;
    });
  }

  function handleBlur(field: string, validator: () => string | null) {
    return () => {
      const err = validator();
      setFieldError(field, err);
    };
  }

  function handleModeSwitch(mode: DeviceFormModel['mode']) {
    applyProfileGenerationRef.current += 1;
    resetPartialSubmitProgress();
    setForm((current) => resetDeviceFormMode(current, mode));
    if (mode === 'virtual') {
      setCredentialSelection({ selectedIds: [], winboxId: '' });
    }
    setError(null);
    setFieldErrors({});
  }

  useEffect(() => {
    const staleGuard = createAsyncStaleGuard();
    const controller = new AbortController();

    fetchSNMPProfiles(controller.signal)
      .then((nextProfiles) => {
        staleGuard.run(() => setProfiles(nextProfiles));
      })
      .catch(() => {
        /* non-fatal */
      });

    fetchCredentialProfiles(controller.signal)
      .then((nextProfiles) => {
        staleGuard.run(() => setCredentialProfiles(nextProfiles));
      })
      .catch(() => {
        /* non-fatal */
      });

    checkPrometheusHealth(controller.signal)
      .then((result) => {
        staleGuard.run(() => {
          const nextAvailable = result.enabled !== false && result.available;
          setPrometheusAvailable(nextAvailable);
          if (!nextAvailable) {
            setForm((current) => ({ ...current, metricsMode: 'snmp' }));
          }
        });
      })
      .catch(() => {
        staleGuard.run(() => {
          setPrometheusAvailable(false);
          setForm((current) => ({ ...current, metricsMode: 'snmp' }));
        });
      });

    return () => {
      staleGuard.cancel();
      controller.abort();
    };
  }, []);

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

  function buildCreatePayloadForCurrentScope() {
    const payload = buildCreateDevicePayload(form);
    if (!mapContext) {
      return payload;
    }
    const { area_ids: _areaIds, ...payloadWithoutAreaIds } = payload;
    return { ...payloadWithoutAreaIds, skip_primary_map_membership: true };
  }

  function currentMapAddressConflictMessage(
    payload: ReturnType<typeof buildCreatePayloadForCurrentScope>,
  ) {
    if (!mapContext) {
      return null;
    }
    const payloadAddresses = (payload.addresses ?? [{ address: payload.ip ?? '' }])
      .map((address) => ({
        raw: address.address,
        normalized: normalizeDeviceLookupValue(address.address),
      }))
      .filter((address) => address.normalized !== '');
    if (payloadAddresses.length === 0) {
      return null;
    }
    const existingAddresses = devices.flatMap(deviceAddressLookupValues);
    const conflict = payloadAddresses.find((address) =>
      existingAddresses.includes(address.normalized),
    );
    return conflict ? duplicateMapDeviceAddressMessage(conflict.raw) : null;
  }

  async function assignSelectedCredentials(deviceId: string) {
    const { selectedIds, winboxId } = credentialSelection;
    if (selectedIds.length === 0) return;

    for (const profileId of selectedIds) {
      if (assignedCredentialIdsRef.current.has(profileId)) {
        continue;
      }
      await assignCredentialProfile(deviceId, profileId);
      assignedCredentialIdsRef.current.add(profileId);
    }

    if (winboxId && selectedIds.includes(winboxId) && winboxAssignedRef.current !== winboxId) {
      await setWinBoxProfile(deviceId, winboxId);
      winboxAssignedRef.current = winboxId;
    }
  }

  async function addDeviceToCurrentMap(deviceId: string) {
    if (!mapContext) {
      return;
    }
    if (!addedToMapRef.current) {
      await addDeviceToCanvasMap(mapContext.mapId, deviceId, {
        include_connected_links: true,
      });
      addedToMapRef.current = true;
    }
    if (form.areaIds.length > 0) {
      await updateCanvasMapDeviceAreas(mapContext.mapId, {
        device_ids: [deviceId],
        area_ids: form.areaIds,
      });
    }
    if (form.mode === 'virtual' && form.virtual.visualColor) {
      await updateCanvasMapDeviceVisualColor(mapContext.mapId, deviceId, {
        visual_color: normalizeVirtualNodeColor(form.virtual.visualColor),
      });
    }
  }

  async function addExistingDeviceToCurrentMapOnDuplicate(
    err: unknown,
    payload: ReturnType<typeof buildCreatePayloadForCurrentScope>,
  ): Promise<DuplicateDeviceAddResult> {
    if (!mapContext || !isDuplicateDeviceValidationError(err)) {
      return { status: 'not-handled' };
    }

    const lookupValues = new Set(
      [payload.ip, payload.hostname, ...(payload.addresses ?? []).map((address) => address.address)]
        .map(normalizeDeviceLookupValue)
        .filter(Boolean),
    );
    if (lookupValues.size === 0) {
      return { status: 'not-handled' };
    }

    try {
      const existingDevice = (await fetchDevices()).find(
        (device) =>
          lookupValues.has(normalizeDeviceLookupValue(device.ip)) ||
          lookupValues.has(normalizeDeviceLookupValue(device.hostname)) ||
          deviceAddressLookupValues(device).some((address) => lookupValues.has(address)),
      );
      if (!mountedRef.current) {
        return { status: 'error' };
      }
      if (!existingDevice) {
        return { status: 'not-handled' };
      }
      const requestedVirtual = form.mode === 'virtual';
      if ((existingDevice.device_type === 'virtual') !== requestedVirtual) {
        return { status: 'not-handled' };
      }

      createdDeviceIdRef.current = existingDevice.id;
      if (!requestedVirtual) {
        await assignSelectedCredentials(existingDevice.id);
        if (!mountedRef.current) {
          return { status: 'error' };
        }
      }

      await addDeviceToCurrentMap(existingDevice.id);
      return { status: 'added', deviceId: existingDevice.id };
    } catch (mapErr) {
      if (mountedRef.current) {
        setError(formatSubmitError(mapErr, 'Failed to add existing device to map.'));
      }
      return { status: 'error' };
    }
  }

  async function applyProfile(profileId: string) {
    const profile = profiles.find((p) => p.id === profileId);
    if (!profile) return;
    const generation = applyProfileGenerationRef.current + 1;
    applyProfileGenerationRef.current = generation;
    setError(null);
    try {
      const revealed = await revealSNMPProfile(profile.id, 'apply SNMP profile to device form');
      if (
        !mountedRef.current ||
        isVirtualRef.current ||
        applyProfileGenerationRef.current !== generation
      ) {
        return;
      }
      setForm((current) => applySNMPProfile(current, revealed));
    } catch (err) {
      if (
        !mountedRef.current ||
        isVirtualRef.current ||
        applyProfileGenerationRef.current !== generation
      ) {
        return;
      }
      setError(err instanceof Error ? err.message : 'Failed to reveal SNMP profile.');
    }
  }

  function handleMetricsModeChange(value: MetricsMode) {
    if (
      (value === 'prometheus' || value === 'prometheus_snmp_fallback') &&
      prometheusAvailable !== true
    ) {
      return; // guard against selecting unavailable or checking option
    }
    updateForm({ metricsMode: value });
  }

  function toggleCredentialProfile(profileId: string) {
    setCredentialSelection((current) => {
      if (current.selectedIds.includes(profileId)) {
        return {
          selectedIds: current.selectedIds.filter((id) => id !== profileId),
          winboxId: current.winboxId === profileId ? '' : current.winboxId,
        };
      }
      return {
        selectedIds: [...current.selectedIds, profileId],
        winboxId: current.winboxId,
      };
    });
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (inFlightSubmitRef.current) return;

    if (isVirtual) {
      // Validate virtual mode fields
      const errors: Record<string, string> = {};
      const displayNameErr =
        validateRequired(form.displayName, 'Display Name') ??
        validateMaxLength(form.displayName, MAX_STRING_LENGTH, 'Display name');
      if (displayNameErr) errors['displayName'] = displayNameErr;
      if (form.ip.trim()) {
        const virtualIpErr = validateIPOrHostname(form.ip.trim());
        if (virtualIpErr) errors['virtualIp'] = virtualIpErr;
      }
      if (Object.keys(errors).length > 0) {
        setFieldErrors(errors);
        return;
      }
      setError(null);
      const payload = buildCreatePayloadForCurrentScope();
      if (!createdDeviceIdRef.current) {
        const mapAddressConflict = currentMapAddressConflictMessage(payload);
        if (mapAddressConflict) {
          setError(mapAddressConflict);
          return;
        }
      }

      inFlightSubmitRef.current = true;
      setLoading(true);
      let failedStep: 'create' | 'map' = 'create';
      try {
        let deviceId = createdDeviceIdRef.current;
        if (!deviceId) {
          const created = await createDevice(payload);
          if (!mountedRef.current) return;
          deviceId = created.id;
          createdDeviceIdRef.current = deviceId;
        }
        failedStep = 'map';
        await addDeviceToCurrentMap(deviceId);
        if (!mountedRef.current) return;
        resetPartialSubmitProgress();
        onDeviceAdded(deviceId);
      } catch (err) {
        if (!mountedRef.current) return;
        if (failedStep === 'create') {
          const duplicateAddResult = await addExistingDeviceToCurrentMapOnDuplicate(err, payload);
          if (!mountedRef.current) return;
          if (duplicateAddResult.status === 'added') {
            resetPartialSubmitProgress();
            onDeviceAdded(duplicateAddResult.deviceId);
            return;
          }
          if (duplicateAddResult.status === 'error') return;
          setError(formatSubmitError(err, 'Failed to add virtual node.'));
        } else {
          const detail = formatSubmitError(err, 'Failed to add virtual node to map.');
          setError(`Virtual node was created, but adding it to this map failed: ${detail}`);
        }
      } finally {
        inFlightSubmitRef.current = false;
        if (mountedRef.current) {
          setLoading(false);
        }
      }
      return;
    }

    // Validate physical mode fields
    const errors: Record<string, string> = {};
    const hostnameErr = validateIPOrHostname(form.hostname.trim());
    if (hostnameErr) errors['hostname'] = hostnameErr;
    const probePortsErr = validateProbePorts(form.probePorts);
    if (probePortsErr) errors['probePorts'] = probePortsErr;
    Object.assign(
      errors,
      validateAdditionalAddressRows(form.additionalAddresses, form.hostname.trim(), {
        includeProbePorts: true,
      }),
    );
    const displayNameErr = validateMaxLength(form.displayName, MAX_STRING_LENGTH, 'Display name');
    if (displayNameErr) errors['displayName'] = displayNameErr;
    if (usesPrometheus) {
      const labelValueErr = validateMaxLength(
        form.prometheus.labelValue,
        MAX_STRING_LENGTH,
        'Label value',
      );
      if (labelValueErr) errors['prometheusLabelValue'] = labelValueErr;
    }
    if (!isV3) {
      const communityErr = validateMaxLength(
        form.snmp.community,
        MAX_STRING_LENGTH,
        'Community string',
      );
      if (communityErr) errors['community'] = communityErr;
    } else {
      const usernameErr = validateMaxLength(form.snmp.username, MAX_STRING_LENGTH, 'Username');
      if (usernameErr) errors['username'] = usernameErr;
    }
    if (Object.keys(errors).length > 0) {
      setFieldErrors(errors);
      return;
    }

    setError(null);
    const payload = buildCreatePayloadForCurrentScope();
    if (!createdDeviceIdRef.current) {
      const mapAddressConflict = currentMapAddressConflictMessage(payload);
      if (mapAddressConflict) {
        setError(mapAddressConflict);
        return;
      }
    }

    inFlightSubmitRef.current = true;
    setLoading(true);
    let failedStep: 'create' | 'credentials' | 'map' = 'create';
    try {
      let deviceId = createdDeviceIdRef.current;
      if (!deviceId) {
        const created = await createDevice(payload);
        if (!mountedRef.current) return;
        deviceId = created.id;
        createdDeviceIdRef.current = deviceId;
      }
      failedStep = 'credentials';
      await assignSelectedCredentials(deviceId);
      if (!mountedRef.current) return;
      failedStep = 'map';
      await addDeviceToCurrentMap(deviceId);
      if (!mountedRef.current) return;
      resetPartialSubmitProgress();
      onDeviceAdded(deviceId);
    } catch (err) {
      if (!mountedRef.current) return;
      if (failedStep === 'create') {
        const duplicateAddResult = await addExistingDeviceToCurrentMapOnDuplicate(err, payload);
        if (!mountedRef.current) return;
        if (duplicateAddResult.status === 'added') {
          resetPartialSubmitProgress();
          onDeviceAdded(duplicateAddResult.deviceId);
          return;
        }
        if (duplicateAddResult.status === 'error') return;
        setError(formatSubmitError(err, 'Failed to add device.'));
      } else if (failedStep === 'credentials') {
        const detail = formatSubmitError(err, 'Failed to assign credentials.');
        setError(
          `Device was created, but assigning credentials failed: ${detail}. Retry to finish setup.`,
        );
      } else {
        const detail = formatSubmitError(err, 'Failed to add device to map.');
        setError(
          `Device was created, but adding it to this map failed: ${detail}. Retry to finish setup.`,
        );
      }
    } finally {
      inFlightSubmitRef.current = false;
      if (mountedRef.current) {
        setLoading(false);
      }
    }
  }

  const inputClass =
    'w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg placeholder-on-bg-muted focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none';
  const selectClass =
    'w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none';
  const labelClass = 'text-xs font-medium uppercase tracking-widest text-on-bg-secondary';

  return (
    <form
      noValidate
      onSubmit={(e) => {
        void handleSubmit(e);
      }}
      className="space-y-4 p-4 transition-colors duration-200"
    >
      {/* Device mode toggle */}
      <div className="flex rounded-lg bg-surface p-0.5">
        <button
          type="button"
          className={`flex-1 rounded-md px-3 py-1.5 text-xs font-medium transition-colors ${
            !isVirtual ? 'bg-primary text-on-primary' : 'text-on-bg-secondary hover:text-on-bg'
          }`}
          onClick={() => handleModeSwitch('physical')}
        >
          Physical Device
        </button>
        <button
          type="button"
          className={`flex-1 rounded-md px-3 py-1.5 text-xs font-medium transition-colors ${
            isVirtual ? 'bg-primary text-on-primary' : 'text-on-bg-secondary hover:text-on-bg'
          }`}
          onClick={() => handleModeSwitch('virtual')}
        >
          Virtual Node
        </button>
      </div>

      {isVirtual ? (
        <div className="space-y-4">
          {/* Display Name (required) */}
          <div className="space-y-1.5">
            <label className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
              Display Name <span className="text-status-down">*</span>
            </label>
            <input
              type="text"
              value={form.displayName}
              onChange={(e) => {
                updateForm({ displayName: e.target.value });
                setFieldError('displayName', null);
              }}
              onBlur={handleBlur(
                'displayName',
                () =>
                  validateRequired(form.displayName, 'Display Name') ??
                  validateMaxLength(form.displayName, MAX_STRING_LENGTH, 'Display name'),
              )}
              placeholder="e.g. ISP Gateway"
              className={`w-full rounded-lg border bg-elevated px-3 py-2 text-sm text-on-bg placeholder:text-on-bg-muted focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none${fieldErrors['displayName'] ? ' border-status-down' : ' border-outline-subtle'}`}
              required
            />
            {fieldErrors['displayName'] && (
              <p className="mt-1 text-xs text-status-down">{fieldErrors['displayName']}</p>
            )}
          </div>

          {/* Subtype 2x2 grid */}
          <div className="space-y-1.5">
            <label className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
              Type
            </label>
            <div className="grid grid-cols-2 gap-2">
              {(
                [
                  { value: 'internet', label: 'Internet', icon: 'language' },
                  { value: 'cloud', label: 'Cloud', icon: 'cloud' },
                  { value: 'server', label: 'Server', icon: 'dns' },
                  { value: 'generic', label: 'Generic', icon: 'hub' },
                ] as const
              ).map((st) => (
                <button
                  key={st.value}
                  type="button"
                  onClick={() => updateVirtual({ subtype: st.value })}
                  className={`flex flex-col items-center gap-1.5 rounded-lg border-2 px-3 py-3 transition-colors ${
                    form.virtual.subtype === st.value
                      ? 'border-primary-border bg-primary-soft'
                      : 'border-outline-subtle bg-elevated hover:border-outline'
                  }`}
                >
                  <MaterialIcon
                    name={st.icon}
                    size={24}
                    className={
                      form.virtual.subtype === st.value ? 'text-primary' : 'text-on-bg-secondary'
                    }
                  />
                  <span
                    className={`text-xs font-medium ${
                      form.virtual.subtype === st.value ? 'text-primary' : 'text-on-bg-secondary'
                    }`}
                  >
                    {st.label}
                  </span>
                </button>
              ))}
            </div>
          </div>

          {mapContext && (
            <div className="space-y-1.5">
              <label
                htmlFor="virtual-node-color"
                className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary"
              >
                Virtual node color
              </label>
              <div className="flex items-center gap-2">
                <input
                  id="virtual-node-color"
                  aria-label="Virtual node color"
                  type="color"
                  value={form.virtual.visualColor ?? defaultVirtualNodeColor}
                  onChange={(e) =>
                    updateVirtual({ visualColor: normalizeVirtualNodeColor(e.target.value) })
                  }
                  className="h-10 w-12 shrink-0 cursor-pointer rounded-lg border border-outline-subtle bg-elevated p-1"
                />
                <button
                  type="button"
                  onClick={() => updateVirtual({ visualColor: null })}
                  className="rounded-lg bg-surface-high px-3 py-2 text-xs font-medium text-on-bg-secondary transition-colors hover:text-on-bg"
                >
                  Use area/default color
                </button>
              </div>
            </div>
          )}

          {/* IP Address (optional) */}
          <div className="space-y-1.5">
            <label className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
              IP Address{' '}
              <span className="normal-case tracking-normal text-on-bg-muted">(optional)</span>
            </label>
            <input
              type="text"
              value={form.ip}
              onChange={(e) => {
                updateForm({ ip: e.target.value });
                setFieldError('virtualIp', null);
              }}
              onBlur={handleBlur('virtualIp', () =>
                form.ip.trim() ? validateIPOrHostname(form.ip.trim()) : null,
              )}
              placeholder="e.g. 203.0.113.1"
              className={`w-full rounded-lg border bg-elevated px-3 py-2 text-sm text-on-bg placeholder:text-on-bg-muted focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none${fieldErrors['virtualIp'] ? ' border-status-down' : ' border-outline-subtle'}`}
            />
            {fieldErrors['virtualIp'] && (
              <p className="mt-1 text-xs text-status-down">{fieldErrors['virtualIp']}</p>
            )}
          </div>
        </div>
      ) : (
        <>
          {/* Prometheus unavailable warning */}
          {prometheusAvailable === false && (
            <div className="rounded-lg border border-status-warning-border bg-status-warning-bg px-3 py-2 text-xs text-on-bg">
              Prometheus is not configured or unreachable. Only SNMP Direct is available.
            </div>
          )}

          <div className="space-y-2">
            <label className={labelClass}>
              IP Address <span className="text-status-down">*</span>
            </label>
            <input
              type="text"
              value={form.hostname}
              onChange={(e) => {
                updateForm({ hostname: e.target.value, ip: e.target.value });
                setFieldError('hostname', null);
              }}
              onBlur={handleBlur('hostname', () => validateIPOrHostname(form.hostname.trim()))}
              placeholder="192.168.1.1"
              required
              className={`${inputClass}${fieldErrors['hostname'] ? ' border-status-down' : ''}`}
            />
            {fieldErrors['hostname'] && (
              <p className="mt-1 text-xs text-status-down">{fieldErrors['hostname']}</p>
            )}
          </div>

          <div className="space-y-2">
            <label htmlFor="probe-ports" className={labelClass}>
              Probe ports
            </label>
            <input
              id="probe-ports"
              aria-label="Probe ports"
              type="text"
              value={form.probePorts}
              onChange={(e) => {
                updateForm({ probePorts: e.target.value });
                setFieldError('probePorts', null);
              }}
              onBlur={handleBlur('probePorts', () => validateProbePorts(form.probePorts))}
              placeholder="22,8291"
              className={`${inputClass}${fieldErrors['probePorts'] ? ' border-status-down' : ''}`}
            />
            {fieldErrors['probePorts'] && (
              <p className="mt-1 text-xs text-status-down">{fieldErrors['probePorts']}</p>
            )}
          </div>

          <AdditionalAddressesEditor
            addresses={form.additionalAddresses}
            fieldErrors={fieldErrors}
            idPrefix="additional-address"
            rowTestIdPrefix="additional-address-row"
            validateAddressOnBlur
            onAddressesChange={(additionalAddresses) => updateForm({ additionalAddresses })}
            onFieldError={setFieldError}
          />

          {/* Metrics & Collection Mode */}
          <div className="space-y-2">
            <label className={labelClass}>Metrics Source</label>
            <select
              value={form.metricsMode}
              onChange={(e) => handleMetricsModeChange(e.target.value as MetricsMode)}
              className={selectClass}
            >
              <option value="snmp">SNMP Direct</option>
              <option value="prometheus" disabled={prometheusDisabled}>
                {formatPrometheusOptionLabel('Prometheus', prometheusAvailable)}
              </option>
              <option value="prometheus_snmp_fallback" disabled={prometheusDisabled}>
                {formatPrometheusOptionLabel('Prometheus + SNMP Fallback', prometheusAvailable)}
              </option>
            </select>
            {form.metricsMode === 'prometheus' && (
              <p className="text-xs text-on-bg-secondary/70">
                Metrics from Prometheus only. No fallback if Prometheus is unreachable.
              </p>
            )}
            {form.metricsMode === 'prometheus_snmp_fallback' && (
              <p className="text-xs text-on-bg-secondary/70">
                Metrics from Prometheus. Falls back to SNMP if Prometheus is unavailable or has no
                data.
              </p>
            )}
          </div>

          <div className="space-y-2">
            <label htmlFor="topology-discovery-mode" className={labelClass}>
              Topology Discovery
            </label>
            <select
              id="topology-discovery-mode"
              value={form.topologyDiscoveryMode}
              onChange={(e) =>
                updateForm({
                  topologyDiscoveryMode: e.target.value as TopologyDiscoveryMode,
                })
              }
              className={selectClass}
            >
              {TOPOLOGY_DISCOVERY_MODE_OPTIONS.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </select>
            <p className="text-xs text-on-bg-secondary/70">
              Selected mode:{' '}
              <span className="font-medium">
                {formatTopologyDiscoveryMode(form.topologyDiscoveryMode)}
              </span>
              .
              {form.metricsMode === 'prometheus'
                ? ' Prometheus-only devices skip SNMP topology discovery until SNMP or fallback mode is enabled.'
                : ' Bootstrap once runs an initial discovery window, may queue one follow-up to fill missing ports, then auto-disables.'}
            </p>
          </div>

          {/* Prometheus label config */}
          {usesPrometheus && (
            <div className="space-y-2 bg-surface-high rounded-lg p-3">
              <p className={labelClass}>Prometheus Target</p>
              <div className="space-y-1">
                <label className="text-xs text-on-bg-secondary">Label</label>
                <select
                  value={form.prometheus.labelName}
                  onChange={(e) => updatePrometheus({ labelName: e.target.value })}
                  className={selectClass}
                >
                  <option value="instance">instance (IP address)</option>
                  <option value="identity">identity</option>
                  <option value="vendor">vendor</option>
                </select>
              </div>
              <div className="space-y-1">
                <label className="text-xs text-on-bg-secondary">
                  Value
                  {form.prometheus.labelName === 'instance' ? ' (defaults to IP if blank)' : ''}
                </label>
                <input
                  type="text"
                  value={form.prometheus.labelValue}
                  onChange={(e) => {
                    updatePrometheus({ labelValue: e.target.value });
                    setFieldError('prometheusLabelValue', null);
                  }}
                  onBlur={handleBlur('prometheusLabelValue', () =>
                    validateMaxLength(form.prometheus.labelValue, MAX_STRING_LENGTH, 'Label value'),
                  )}
                  placeholder={
                    form.prometheus.labelName === 'instance'
                      ? form.hostname || '192.168.1.1'
                      : 'e.g. my-router'
                  }
                  className={`${inputClass}${fieldErrors['prometheusLabelValue'] ? ' border-status-down' : ''}`}
                />
                {fieldErrors['prometheusLabelValue'] && (
                  <p className="mt-1 text-xs text-status-down">
                    {fieldErrors['prometheusLabelValue']}
                  </p>
                )}
              </div>
            </div>
          )}

          {/* SNMP Credentials — visible when metrics source uses SNMP */}
          {usesSNMP && (
            <SnmpCredentialsFields
              variant="create"
              snmp={form.snmp}
              profiles={profiles}
              fieldErrors={fieldErrors}
              onSnmpChange={updateSnmp}
              onFieldError={setFieldError}
              onProfileSelected={(profileId) => {
                void applyProfile(profileId);
              }}
            />
          )}

          <div className="space-y-2">
            <label className={labelClass}>
              Custom Name <span className="text-on-bg-secondary/50">(optional)</span>
            </label>
            <input
              type="text"
              value={form.displayName}
              onChange={(e) => {
                updateForm({ displayName: e.target.value });
                setFieldError('displayName', null);
              }}
              onBlur={handleBlur('displayName', () =>
                validateMaxLength(form.displayName, MAX_STRING_LENGTH, 'Display name'),
              )}
              placeholder="Auto-discovered from SNMP / Prometheus"
              className={`${inputClass}${fieldErrors['displayName'] ? ' border-status-down' : ''}`}
            />
            {fieldErrors['displayName'] && (
              <p className="mt-1 text-xs text-status-down">{fieldErrors['displayName']}</p>
            )}
          </div>

          <VendorSelect
            value={form.vendor}
            optional
            containerClassName="space-y-2"
            helpTextClassName="text-xs text-on-bg-secondary/70"
            selectClassName={selectClass}
            onChange={(vendor) => updateForm({ vendor })}
          />

          <div className="space-y-3 bg-surface-high rounded-lg p-3">
            <p className={labelClass}>Credentials</p>
            {credentialProfiles.length === 0 ? (
              <p className="text-xs text-on-bg-secondary">
                No credential profiles available. Create one in Settings to assign it here.
              </p>
            ) : (
              <div className="space-y-2">
                {credentialProfiles.map((profile) => {
                  const selected = credentialSelection.selectedIds.includes(profile.id);
                  return (
                    <div key={profile.id} className="rounded-lg bg-elevated px-3 py-2">
                      <label className="flex items-center gap-2">
                        <input
                          type="checkbox"
                          checked={selected}
                          onChange={() => toggleCredentialProfile(profile.id)}
                          aria-label={`Assign ${profile.name}`}
                          className="h-4 w-4 accent-primary"
                        />
                        <span className="min-w-0 flex-1 truncate text-sm font-medium text-on-bg">
                          {profile.name}
                        </span>
                        <span className="shrink-0 rounded-full bg-surface px-2 py-0.5 text-xs text-on-bg-secondary">
                          {profile.role}
                        </span>
                      </label>
                      {selected && (
                        <label className="mt-2 flex items-center gap-2 pl-6 text-xs text-on-bg-secondary">
                          <input
                            type="radio"
                            name="add-device-winbox-profile"
                            checked={credentialSelection.winboxId === profile.id}
                            onChange={() =>
                              setCredentialSelection((current) => ({
                                ...current,
                                winboxId: profile.id,
                              }))
                            }
                            aria-label={`Use ${profile.name} for WinBox`}
                            className="h-3.5 w-3.5 accent-primary"
                          />
                          WinBox
                        </label>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        </>
      )}

      {/* Areas multi-select -- shared between both modes */}
      <AreaMultiSelect
        areas={areas}
        selectedAreaIds={form.areaIds}
        label="Area"
        optional
        hideWhenEmpty
        hideSelectWhenAllAssigned
        containerClassName="space-y-2"
        selectClassName={selectClass}
        onChange={(areaIds) => updateForm({ areaIds })}
      />

      {error && (
        <p
          role="alert"
          className="rounded-lg border border-status-down-border bg-status-down-bg px-3 py-2 text-xs text-status-down"
        >
          {error}
        </p>
      )}

      <button
        type="submit"
        disabled={loading}
        className="w-full rounded-lg bg-primary px-4 py-2 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-50"
      >
        {loading ? 'Adding...' : isVirtual ? 'Add Virtual Node' : 'Add Device'}
      </button>
    </form>
  );
}
