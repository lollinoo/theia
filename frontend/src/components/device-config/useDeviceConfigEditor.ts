/**
 * Coordinates device config editor state for device configuration.
 * Keeps validation, save preparation, dirty-state protection, and cleanup behavior outside presentational sections.
 */
import {
  type Dispatch,
  type FormEvent,
  type MutableRefObject,
  type SetStateAction,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';

import {
  revealSNMPProfile,
  updateCanvasMapDeviceAreas,
  updateCanvasMapDeviceVisualColor,
  updateDevice,
} from '../../api/client';
import { ServerError, ValidationError } from '../../api/errors';
import type { Device } from '../../types/api';
import {
  MAX_STRING_LENGTH,
  validateIPOrHostname,
  validateMaxLength,
  validateRequired,
} from '../../utils/validation';
import { validateAdditionalAddressRows } from '../forms/AdditionalAddressesEditor';
import {
  applySNMPProfile,
  createDeviceConfigFormModel,
  type DeviceFormModel,
  normalizeVirtualNodeColor,
} from '../forms/deviceFormModels';
import { buildUpdateDevicePayload, validateProbePorts } from '../forms/deviceFormSubmitters';

type DeviceUpdatePayload = Parameters<typeof updateDevice>[1];

interface DeviceConfigEditorOptions {
  device: Device;
  readOnly: boolean;
  mapContext?: {
    mapId: string;
    mapName: string;
  };
  onDeviceUpdated: (updated: Device) => void;
  isVirtual?: boolean;
}

function buildDeviceConfigSyncKey(device: Device, isVirtual: boolean): string {
  return JSON.stringify({
    id: device.id,
    isVirtual,
    hostname: device.hostname,
    ip: device.ip,
    displayName: device.tags?.display_name ?? '',
    notes: device.notes ?? '',
    vendor: device.vendor ?? '',
    metricsSource: device.metrics_source ?? 'snmp',
    topologyDiscoveryMode: device.topology_discovery_mode ?? 'inherit',
    areaIds: [...(device.area_ids ?? [])].sort(),
    prometheusLabelName: device.prometheus_label_name || 'instance',
    prometheusLabelValue: device.prometheus_label_value || '',
    probePorts: device.probe_ports ?? [],
    addresses: (device.addresses ?? []).map((address) => ({
      address: address.address,
      role: address.role,
      label: address.label,
      isPrimary: address.is_primary,
      priority: address.priority,
      probePorts: address.probe_ports ?? [],
    })),
    virtualSubtype: device.tags?.virtual_subtype ?? 'internet',
    mapVisualColor: device.map_visual_color ?? null,
  });
}

function sameAreaIds(first: string[], second: string[]): boolean {
  if (first.length !== second.length) return false;
  const sortedFirst = [...first].sort();
  const sortedSecond = [...second].sort();
  return sortedFirst.every((value, index) => value === sortedSecond[index]);
}

function sameStringRecord(
  first: Record<string, string> | undefined,
  second: Record<string, string> | undefined,
): boolean {
  const firstEntries = Object.entries(first ?? {}).sort(([left], [right]) =>
    left.localeCompare(right),
  );
  const secondEntries = Object.entries(second ?? {}).sort(([left], [right]) =>
    left.localeCompare(right),
  );
  if (firstEntries.length !== secondEntries.length) return false;
  return firstEntries.every(
    ([key, value], index) =>
      secondEntries[index]?.[0] === key && secondEntries[index]?.[1] === value,
  );
}

function normalizeAddressLookupValue(value: string): string {
  return value.trim().toLowerCase();
}

type DeviceAddressPayload = NonNullable<DeviceUpdatePayload['addresses']>[number];

function normalizeProbePorts(ports: number[] | null | undefined): number[] {
  return [...(ports ?? [])];
}

function probePortsEqual(
  first: number[] | null | undefined,
  second: number[] | null | undefined,
): boolean {
  const normalizedFirst = normalizeProbePorts(first);
  const normalizedSecond = normalizeProbePorts(second);
  if (normalizedFirst.length !== normalizedSecond.length) return false;
  return normalizedFirst.every((value, index) => value === normalizedSecond[index]);
}

function normalizeDeviceAddressPayloadRole(role: string | undefined): string {
  return normalizeAddressLookupValue(role ?? 'other') || 'other';
}

function normalizeDeviceAddressPayload(address: DeviceAddressPayload): {
  normalizedAddress: string;
  address: string;
  role: string;
  label: string;
  isPrimary: boolean;
  priority: number;
  hasExplicitProbePorts: boolean;
  probePorts: number[] | null;
} {
  return {
    normalizedAddress: normalizeAddressLookupValue(address.address),
    address: normalizeAddressLookupValue(address.address),
    role: normalizeDeviceAddressPayloadRole(address.role),
    label: address.label ?? '',
    isPrimary: Boolean(address.is_primary),
    priority: address.priority ?? 0,
    hasExplicitProbePorts: Reflect.has(address, 'probe_ports'),
    probePorts: address.probe_ports ?? null,
  };
}

function deviceAddressPayloadRowsEquivalent(
  payloadAddress: ReturnType<typeof normalizeDeviceAddressPayload>,
  deviceAddress: Device['addresses'][number],
): boolean {
  if (
    payloadAddress.normalizedAddress !== normalizeAddressLookupValue(deviceAddress.address) ||
    payloadAddress.role !== normalizeAddressLookupValue(deviceAddress.role) ||
    payloadAddress.label.trim() !== deviceAddress.label.trim() ||
    payloadAddress.isPrimary !== deviceAddress.is_primary ||
    payloadAddress.priority !== deviceAddress.priority
  ) {
    return false;
  }

  if (payloadAddress.role !== 'primary' && payloadAddress.hasExplicitProbePorts) {
    return probePortsEqual(payloadAddress.probePorts, deviceAddress.probe_ports);
  }
  return true;
}

function deviceAddressPayloadHasChanges(
  device: Device,
  payloadAddresses: DeviceUpdatePayload['addresses'],
): boolean {
  if (payloadAddresses === undefined) return false;

  const normalizedPayloadAddresses = payloadAddresses
    .map(normalizeDeviceAddressPayload)
    .filter((address) => address.normalizedAddress !== '');

  if (normalizedPayloadAddresses.length !== (device.addresses?.length ?? 0)) return true;

  const normalizedDeviceAddresses = new Map(
    (device.addresses ?? []).map((address) => [
      normalizeAddressLookupValue(address.address),
      address,
    ]),
  );

  return normalizedPayloadAddresses.some((payloadAddress) => {
    const deviceAddress = normalizedDeviceAddresses.get(payloadAddress.normalizedAddress);
    if (!deviceAddress) return true;
    return !deviceAddressPayloadRowsEquivalent(payloadAddress, deviceAddress);
  });
}

function deviceConfigGlobalPayloadHasChanges(
  device: Device,
  payload: DeviceUpdatePayload,
): boolean {
  if (payload.hostname !== undefined && payload.hostname !== device.hostname) return true;
  if (payload.ip !== undefined && payload.ip !== device.ip) return true;
  if (payload.notes !== undefined && payload.notes !== (device.notes ?? null)) return true;
  if (payload.snmp !== undefined) return true;
  if (payload.tags !== undefined && !sameStringRecord(payload.tags, device.tags)) return true;
  if (payload.vendor !== undefined && payload.vendor !== device.vendor) return true;
  if (payload.metrics_source !== undefined && payload.metrics_source !== device.metrics_source) {
    return true;
  }
  if (
    payload.prometheus_label_name !== undefined &&
    payload.prometheus_label_name !== device.prometheus_label_name
  ) {
    return true;
  }
  if (
    payload.prometheus_label_value !== undefined &&
    payload.prometheus_label_value !== device.prometheus_label_value
  ) {
    return true;
  }
  if (
    payload.topology_discovery_mode !== undefined &&
    payload.topology_discovery_mode !== device.topology_discovery_mode
  ) {
    return true;
  }
  if (payload.area_ids !== undefined && !sameAreaIds(payload.area_ids, device.area_ids ?? [])) {
    return true;
  }
  if (
    payload.probe_ports !== undefined &&
    !probePortsEqual(payload.probe_ports, device.probe_ports)
  ) {
    return true;
  }
  if (deviceAddressPayloadHasChanges(device, payload.addresses)) {
    return true;
  }
  return false;
}

function normalizeMapVisualColor(color: string | null | undefined): string | null {
  return color ? normalizeVirtualNodeColor(color) : null;
}

function isDeviceConfigFormDirty(form: DeviceFormModel, baseline: DeviceFormModel): boolean {
  if (
    form.mode !== baseline.mode ||
    form.hostname !== baseline.hostname ||
    form.ip !== baseline.ip ||
    form.probePorts !== baseline.probePorts ||
    form.displayName !== baseline.displayName ||
    form.notes !== baseline.notes ||
    form.vendor !== baseline.vendor ||
    form.metricsMode !== baseline.metricsMode ||
    form.topologyDiscoveryMode !== baseline.topologyDiscoveryMode ||
    form.prometheus.labelName !== baseline.prometheus.labelName ||
    form.prometheus.labelValue !== baseline.prometheus.labelValue ||
    form.virtual.subtype !== baseline.virtual.subtype ||
    normalizeMapVisualColor(form.virtual.visualColor) !==
      normalizeMapVisualColor(baseline.virtual.visualColor) ||
    !sameAreaIds(form.areaIds, baseline.areaIds)
  ) {
    return true;
  }

  if (
    form.snmp.version !== baseline.snmp.version ||
    form.snmp.community !== baseline.snmp.community ||
    form.snmp.username !== baseline.snmp.username ||
    form.snmp.securityLevel !== baseline.snmp.securityLevel ||
    form.snmp.authProtocol !== baseline.snmp.authProtocol ||
    form.snmp.authPassword !== baseline.snmp.authPassword ||
    form.snmp.privProtocol !== baseline.snmp.privProtocol ||
    form.snmp.privPassword !== baseline.snmp.privPassword
  ) {
    return true;
  }

  if (form.additionalAddresses.length !== baseline.additionalAddresses.length) {
    return true;
  }

  for (let i = 0; i < form.additionalAddresses.length; i += 1) {
    const current = form.additionalAddresses[i];
    const base = baseline.additionalAddresses[i];
    if (
      current.address !== base.address ||
      current.role !== base.role ||
      current.label !== base.label ||
      (current.probePorts ?? '') !== (base.probePorts ?? '')
    ) {
      return true;
    }
  }

  return false;
}

function formatEditError(err: unknown): string {
  if (err instanceof ServerError) {
    return err.correlationId
      ? `Something went wrong (ref: ${err.correlationId})`
      : 'Something went wrong';
  }
  if (err instanceof ValidationError) {
    return err.message;
  }
  return err instanceof Error ? err.message : 'Failed to update device.';
}

function showSaved(
  setter: Dispatch<SetStateAction<boolean>>,
  timerRef: MutableRefObject<number | null>,
) {
  setter(true);
  if (timerRef.current !== null) window.clearTimeout(timerRef.current);
  timerRef.current = window.setTimeout(() => {
    timerRef.current = null;
    setter(false);
  }, 2000);
}

/** Coordinates device config editor behavior for the device configuration workflow. */
export function useDeviceConfigEditor({
  device,
  readOnly,
  mapContext,
  onDeviceUpdated,
  isVirtual,
}: DeviceConfigEditorOptions) {
  const virtualMode = Boolean(isVirtual);
  const [formState, setFormState] = useState(() => {
    const initial = createDeviceConfigFormModel(device, virtualMode);
    return { form: initial, baseline: initial };
  });
  const form = formState.form;
  const baselineForm = formState.baseline;

  const [editLoading, setEditLoading] = useState(false);
  const [editError, setEditError] = useState<string | null>(null);
  const [editSaved, setEditSaved] = useState(false);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [externalUpdateAvailable, setExternalUpdateAvailable] = useState(false);

  const mountedRef = useRef(true);
  const editSavedTimerRef = useRef<number | null>(null);
  const applyProfileGenerationRef = useRef(0);
  const saveGenerationRef = useRef(0);
  const activeSaveIdRef = useRef(0);
  const inFlightSaveRef = useRef(false);

  const usesPrometheus =
    form.metricsMode === 'prometheus' || form.metricsMode === 'prometheus_snmp_fallback';
  const usesSNMP = form.metricsMode === 'snmp' || form.metricsMode === 'prometheus_snmp_fallback';

  const deviceConfigSyncKey = useMemo(
    () => buildDeviceConfigSyncKey(device, virtualMode),
    [device, virtualMode],
  );
  const isDirty = useMemo(() => isDeviceConfigFormDirty(form, baselineForm), [form, baselineForm]);

  const activeDeviceIdRef = useRef(device.id);
  const activeIsVirtualRef = useRef(virtualMode);
  const isDirtyRef = useRef(isDirty);
  const lastDeviceIdentityRef = useRef({ deviceId: device.id, isVirtual: virtualMode });
  const lastAppliedSyncKeyRef = useRef(deviceConfigSyncKey);
  const lastCommittedSyncKeyRef = useRef<string | null>(null);

  useLayoutEffect(() => {
    activeDeviceIdRef.current = device.id;
    activeIsVirtualRef.current = virtualMode;
    isDirtyRef.current = isDirty;
  }, [device.id, virtualMode, isDirty]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      saveGenerationRef.current += 1;
      activeSaveIdRef.current += 1;
      applyProfileGenerationRef.current += 1;
      inFlightSaveRef.current = false;
      if (editSavedTimerRef.current !== null) {
        window.clearTimeout(editSavedTimerRef.current);
        editSavedTimerRef.current = null;
      }
    };
  }, []);

  function updateForm(update: Partial<DeviceFormModel>) {
    setFormState((current) => ({
      ...current,
      form: { ...current.form, ...update },
    }));
  }

  function updateSnmp(update: Partial<DeviceFormModel['snmp']>) {
    setFormState((current) => ({
      ...current,
      form: { ...current.form, snmp: { ...current.form.snmp, ...update } },
    }));
  }

  function updatePrometheus(update: Partial<DeviceFormModel['prometheus']>) {
    setFormState((current) => ({
      ...current,
      form: { ...current.form, prometheus: { ...current.form.prometheus, ...update } },
    }));
  }

  function updateVirtual(update: Partial<DeviceFormModel['virtual']>) {
    setFormState((current) => ({
      ...current,
      form: { ...current.form, virtual: { ...current.form.virtual, ...update } },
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

  function validateDisplayNameField(value: string): string | null {
    return (
      (virtualMode ? validateRequired(value, 'Display Name') : null) ??
      validateMaxLength(value, MAX_STRING_LENGTH, 'Display name')
    );
  }

  function validateIPField(value: string): string | null {
    const trimmed = value.trim();
    if (virtualMode && trimmed === '') {
      return null;
    }
    return validateIPOrHostname(trimmed);
  }

  function reloadExternalUpdate() {
    const nextForm = createDeviceConfigFormModel(device, virtualMode);
    lastAppliedSyncKeyRef.current = deviceConfigSyncKey;
    lastCommittedSyncKeyRef.current = null;
    setFormState({ form: nextForm, baseline: nextForm });
    setFieldErrors({});
    setEditError(null);
    setExternalUpdateAvailable(false);
  }

  function dismissExternalUpdate() {
    lastAppliedSyncKeyRef.current = deviceConfigSyncKey;
    setExternalUpdateAvailable(false);
  }

  useEffect(() => {
    const identityChanged =
      lastDeviceIdentityRef.current.deviceId !== device.id ||
      lastDeviceIdentityRef.current.isVirtual !== virtualMode;

    if (identityChanged) {
      lastDeviceIdentityRef.current = { deviceId: device.id, isVirtual: virtualMode };
      lastAppliedSyncKeyRef.current = deviceConfigSyncKey;
      lastCommittedSyncKeyRef.current = null;
      saveGenerationRef.current += 1;
      activeSaveIdRef.current += 1;
      applyProfileGenerationRef.current += 1;
      inFlightSaveRef.current = false;
      const nextForm = createDeviceConfigFormModel(device, virtualMode);
      setFormState({ form: nextForm, baseline: nextForm });
      setFieldErrors({});
      setEditError(null);
      setEditLoading(false);
      setExternalUpdateAvailable(false);
      return;
    }

    if (deviceConfigSyncKey === lastAppliedSyncKeyRef.current) {
      return;
    }

    // Never clobber or cancel an active save when a mid-save WebSocket update arrives.
    if (inFlightSaveRef.current) {
      return;
    }

    if (lastCommittedSyncKeyRef.current === deviceConfigSyncKey) {
      lastAppliedSyncKeyRef.current = deviceConfigSyncKey;
      lastCommittedSyncKeyRef.current = null;
      const nextBaseline = createDeviceConfigFormModel(device, virtualMode);
      if (!isDirtyRef.current) {
        setFormState({ form: nextBaseline, baseline: nextBaseline });
        setFieldErrors({});
        setExternalUpdateAvailable(false);
      } else {
        setFormState((current) => ({ ...current, baseline: nextBaseline }));
      }
      return;
    }

    if (!isDirtyRef.current) {
      lastAppliedSyncKeyRef.current = deviceConfigSyncKey;
      const nextForm = createDeviceConfigFormModel(device, virtualMode);
      setFormState({ form: nextForm, baseline: nextForm });
      setFieldErrors({});
      setExternalUpdateAvailable(false);
      return;
    }

    setExternalUpdateAvailable(true);
  }, [device, deviceConfigSyncKey, virtualMode]);

  async function applyProfile(profileId: string) {
    const revealDeviceId = device.id;
    const revealIsVirtual = virtualMode;
    const revealGeneration = applyProfileGenerationRef.current + 1;
    applyProfileGenerationRef.current = revealGeneration;
    setEditError(null);
    try {
      const revealed = await revealSNMPProfile(profileId, 'apply SNMP profile to device config');
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== revealDeviceId ||
        activeIsVirtualRef.current !== revealIsVirtual ||
        applyProfileGenerationRef.current !== revealGeneration
      ) {
        return;
      }
      setFormState((current) => ({
        ...current,
        form: applySNMPProfile(current.form, revealed),
      }));
    } catch (err) {
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== revealDeviceId ||
        activeIsVirtualRef.current !== revealIsVirtual ||
        applyProfileGenerationRef.current !== revealGeneration
      ) {
        return;
      }
      setEditError(err instanceof Error ? err.message : 'Failed to reveal SNMP profile.');
    }
  }

  async function handleEditSave(e: FormEvent) {
    e.preventDefault();
    if (readOnly || inFlightSaveRef.current) return;

    const errors: Record<string, string> = {};
    const trimmedIP = form.ip.trim();
    const ipErr = validateIPField(trimmedIP);
    if (ipErr) errors['ip'] = ipErr;

    if (!virtualMode) {
      Object.assign(
        errors,
        validateAdditionalAddressRows(form.additionalAddresses, trimmedIP, {
          includeProbePorts: true,
        }),
      );
      const probePortsErr = validateProbePorts(form.probePorts);
      if (probePortsErr) errors['probePorts'] = probePortsErr;
    }
    const displayNameErr = validateDisplayNameField(form.displayName);
    if (displayNameErr) errors['displayName'] = displayNameErr;
    if (usesPrometheus) {
      const labelValueErr = validateMaxLength(
        form.prometheus.labelValue,
        MAX_STRING_LENGTH,
        'Label value',
      );
      if (labelValueErr) errors['prometheusLabelValue'] = labelValueErr;
    }
    const isV3 = form.snmp.version === '3';
    if (!isV3 && form.snmp.community.trim()) {
      const communityErr = validateMaxLength(
        form.snmp.community,
        MAX_STRING_LENGTH,
        'Community string',
      );
      if (communityErr) errors['community'] = communityErr;
    }
    if (isV3 && form.snmp.username.trim()) {
      const usernameErr = validateMaxLength(form.snmp.username, MAX_STRING_LENGTH, 'Username');
      if (usernameErr) errors['username'] = usernameErr;
    }
    if (Object.keys(errors).length > 0) {
      setFieldErrors(errors);
      return;
    }

    const saveDeviceId = device.id;
    const saveIsVirtual = virtualMode;
    const saveId = activeSaveIdRef.current + 1;
    activeSaveIdRef.current = saveId;
    const saveGeneration = saveGenerationRef.current + 1;
    saveGenerationRef.current = saveGeneration;
    inFlightSaveRef.current = true;

    const isCurrentSave = () =>
      mountedRef.current &&
      activeDeviceIdRef.current === saveDeviceId &&
      activeIsVirtualRef.current === saveIsVirtual &&
      activeSaveIdRef.current === saveId &&
      saveGenerationRef.current === saveGeneration;

    setEditLoading(true);
    setEditError(null);

    let persistedDevice = device;
    let globalUpdated = false;
    let areasUpdated = false;
    let failedStep: 'global' | 'areas' | 'visual_color' = 'global';

    try {
      const payload = buildUpdateDevicePayload(device, form);
      const mapScopedAreaEdit = Boolean(mapContext);
      const mapScopedAreaChanged =
        mapScopedAreaEdit && !sameAreaIds(device.area_ids ?? [], form.areaIds);
      const nextVisualColor = normalizeMapVisualColor(form.virtual.visualColor);
      const currentVisualColor = normalizeMapVisualColor(device.map_visual_color);
      const mapScopedVisualColorEdit =
        Boolean(virtualMode && mapContext) && nextVisualColor !== currentVisualColor;
      const hasMapScopedMutation = mapScopedAreaChanged || mapScopedVisualColorEdit;
      const { area_ids: _areaIds, ...payloadWithoutAreaIds } = payload;
      const globalPayload = mapScopedAreaEdit ? payloadWithoutAreaIds : payload;
      const shouldUpdateGlobal =
        !hasMapScopedMutation || deviceConfigGlobalPayloadHasChanges(device, globalPayload);

      if (shouldUpdateGlobal) {
        failedStep = 'global';
        persistedDevice = await updateDevice(device.id, globalPayload);
        if (!isCurrentSave()) return;
        globalUpdated = true;
      }

      if (mapScopedAreaChanged && mapContext) {
        failedStep = 'areas';
        await updateCanvasMapDeviceAreas(mapContext.mapId, {
          device_ids: [device.id],
          area_ids: form.areaIds,
        });
        if (!isCurrentSave()) return;
        areasUpdated = true;
        persistedDevice = { ...persistedDevice, area_ids: [...form.areaIds] };
      }

      if (mapScopedVisualColorEdit && mapContext) {
        failedStep = 'visual_color';
        await updateCanvasMapDeviceVisualColor(mapContext.mapId, device.id, {
          visual_color: nextVisualColor,
        });
        if (!isCurrentSave()) return;
        persistedDevice = { ...persistedDevice, map_visual_color: nextVisualColor };
      }

      const updated = mapScopedAreaEdit
        ? { ...persistedDevice, area_ids: [...form.areaIds], map_visual_color: nextVisualColor }
        : persistedDevice;
      const nextForm = createDeviceConfigFormModel(updated, virtualMode);
      const nextSyncKey = buildDeviceConfigSyncKey(updated, virtualMode);
      lastCommittedSyncKeyRef.current = null;
      lastAppliedSyncKeyRef.current = nextSyncKey;
      setFormState({ form: nextForm, baseline: nextForm });
      setExternalUpdateAvailable(false);
      showSaved(setEditSaved, editSavedTimerRef);
      onDeviceUpdated(updated);
    } catch (err) {
      if (!isCurrentSave()) return;
      const baseMessage = formatEditError(err);

      if (globalUpdated || areasUpdated) {
        const partialSyncKey = buildDeviceConfigSyncKey(persistedDevice, virtualMode);
        lastCommittedSyncKeyRef.current = partialSyncKey;
        const nextBaseline = createDeviceConfigFormModel(persistedDevice, virtualMode);
        setFormState((current) => ({ ...current, baseline: nextBaseline }));
        onDeviceUpdated(persistedDevice);

        if (failedStep === 'areas') {
          setEditError(`Device settings were saved, but updating map areas failed: ${baseMessage}`);
        } else if (failedStep === 'visual_color') {
          const savedPrefix =
            globalUpdated && areasUpdated
              ? 'Device settings and map areas were saved'
              : globalUpdated
                ? 'Device settings were saved'
                : 'Map areas were saved';
          setEditError(`${savedPrefix}, but updating virtual node color failed: ${baseMessage}`);
        } else {
          setEditError(baseMessage);
        }
      } else {
        setEditError(baseMessage);
      }
    } finally {
      if (isCurrentSave()) {
        inFlightSaveRef.current = false;
        setEditLoading(false);
      }
    }
  }

  return {
    form,
    fieldErrors,
    editLoading,
    editError,
    editSaved,
    usesSNMP,
    isDirty,
    externalUpdateAvailable,
    deviceConfigSyncKey,
    updateForm,
    updateSnmp,
    updatePrometheus,
    updateVirtual,
    setFieldError,
    handleBlur,
    validateIPField,
    validateDisplayNameField,
    applyProfile,
    handleEditSave,
    reloadExternalUpdate,
    dismissExternalUpdate,
  };
}
