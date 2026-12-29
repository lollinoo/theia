/**
 * Renders device form models UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import type { Device, DeviceAddressRole, SNMPProfile } from '../../types/api';

/** Defines default virtual node color constants and helper contracts for the UI component boundary. */
export const defaultVirtualNodeColor = '#00E676';

/** SecondaryDeviceAddressRole excludes primary because the form keeps the primary value in ip. */
export type SecondaryDeviceAddressRole = Exclude<DeviceAddressRole, 'primary'>;

/** DeviceAddressFormRow stores one non-primary editable device address row. */
export interface DeviceAddressFormRow {
  formId?: string;
  address: string;
  role: SecondaryDeviceAddressRole;
  label: string;
  probePorts: string;
}

let nextDeviceAddressFormRowID = 0;

/** Creates a stable local render key for editable device address rows. */
export function createDeviceAddressFormRowID(): string {
  nextDeviceAddressFormRowID += 1;
  return `device-address-row-${nextDeviceAddressFormRowID}`;
}

/** Creates a blank additional address row with a stable local render key. */
export function createEmptyDeviceAddressFormRow(): DeviceAddressFormRow {
  return {
    formId: createDeviceAddressFormRowID(),
    address: '',
    role: 'management',
    label: '',
    probePorts: '',
  };
}

function formatProbePorts(ports: number[] | null | undefined): string {
  return (ports ?? []).join(',');
}

/** Normalizes virtual node color for the UI component boundary. */
export function normalizeVirtualNodeColor(color: string): string {
  const trimmed = color.trim();
  if (/^#[0-9a-fA-F]{6}$/.test(trimmed)) {
    return trimmed.toUpperCase();
  }
  return defaultVirtualNodeColor;
}

/** Describes the device form model contract used by the UI component boundary. */
export interface DeviceFormModel {
  mode: 'physical' | 'virtual';
  hostname: string;
  ip: string;
  probePorts: string;
  additionalAddresses: DeviceAddressFormRow[];
  displayName: string;
  notes: string;
  vendor: string;
  metricsMode: Device['metrics_source'];
  topologyDiscoveryMode: NonNullable<Device['topology_discovery_mode']>;
  areaIds: string[];
  snmp: {
    version: '2c' | '3';
    community: string;
    username: string;
    securityLevel: string;
    authProtocol: string;
    authPassword: string;
    privProtocol: string;
    privPassword: string;
  };
  prometheus: {
    labelName: string;
    labelValue: string;
  };
  virtual: {
    subtype: string;
    visualColor: string | null;
  };
}

/** Creates add device form model for the UI component boundary. */
export function createAddDeviceFormModel(): DeviceFormModel {
  return {
    mode: 'physical',
    hostname: '',
    ip: '',
    probePorts: '',
    additionalAddresses: [],
    displayName: '',
    notes: '',
    vendor: '',
    metricsMode: 'snmp',
    topologyDiscoveryMode: 'inherit',
    areaIds: [],
    snmp: {
      version: '2c',
      community: 'public',
      username: '',
      securityLevel: 'authPriv',
      authProtocol: 'SHA',
      authPassword: '',
      privProtocol: 'AES',
      privPassword: '',
    },
    prometheus: {
      labelName: 'instance',
      labelValue: '',
    },
    virtual: {
      subtype: 'internet',
      visualColor: null,
    },
  };
}

/** Creates device config form model for the UI component boundary. */
export function createDeviceConfigFormModel(device: Device, isVirtual: boolean): DeviceFormModel {
  return {
    ...createAddDeviceFormModel(),
    mode: isVirtual ? 'virtual' : 'physical',
    hostname: device.hostname,
    ip: device.ip,
    probePorts: formatProbePorts(device.probe_ports),
    additionalAddresses: (device.addresses ?? [])
      .filter((address) => !address.is_primary && address.role !== 'primary')
      .map((address) => ({
        formId: createDeviceAddressFormRowID(),
        address: address.address,
        role: address.role === 'primary' ? 'other' : address.role,
        label: address.label,
        probePorts: formatProbePorts(address.probe_ports),
      })),
    displayName: device.tags?.display_name ?? '',
    notes: device.notes ?? '',
    vendor: device.vendor ?? '',
    metricsMode: device.metrics_source ?? 'snmp',
    topologyDiscoveryMode: device.topology_discovery_mode ?? 'inherit',
    areaIds: [...(device.area_ids ?? [])],
    snmp: {
      ...createAddDeviceFormModel().snmp,
      version: '2c',
      community: '',
      username: '',
      authPassword: '',
      privPassword: '',
    },
    prometheus: {
      labelName: device.prometheus_label_name || 'instance',
      labelValue: device.prometheus_label_value || '',
    },
    virtual: {
      subtype: device.tags?.virtual_subtype || 'internet',
      visualColor: isVirtual ? (device.map_visual_color ?? null) : null,
    },
  };
}

/** Resets device form mode for the UI component boundary. */
export function resetDeviceFormMode(
  form: DeviceFormModel,
  nextMode: DeviceFormModel['mode'],
): DeviceFormModel {
  if (nextMode === 'virtual') {
    return {
      ...createAddDeviceFormModel(),
      mode: 'virtual',
      displayName: form.displayName,
      areaIds: form.areaIds,
      virtual: { subtype: form.virtual.subtype, visualColor: form.virtual.visualColor },
    };
  }

  return {
    ...createAddDeviceFormModel(),
    mode: 'physical',
  };
}

/** Formats a Prometheus-backed Metrics Source option label for loading vs unavailable states. */
export function formatPrometheusOptionLabel(
  baseLabel: string,
  prometheusAvailable: boolean | null,
): string {
  if (prometheusAvailable === null) {
    return `${baseLabel} (checking…)`;
  }
  if (!prometheusAvailable) {
    return `${baseLabel} (unavailable)`;
  }
  return baseLabel;
}

/** Applies SNMP profile for the UI component boundary. */
export function applySNMPProfile(form: DeviceFormModel, profile: SNMPProfile): DeviceFormModel {
  const currentDefaults = createAddDeviceFormModel().snmp;
  const version: '2c' | '3' = profile.snmp.version === '3' ? '3' : '2c';

  if (version !== '3') {
    return {
      ...form,
      snmp: {
        version: '2c',
        community:
          profile.snmp.community ?? (profile.snmp.community_set ? form.snmp.community : ''),
        username: '',
        securityLevel: currentDefaults.securityLevel,
        authProtocol: '',
        authPassword: '',
        privProtocol: '',
        privPassword: '',
      },
    };
  }

  const securityLevel = profile.snmp.security_level ?? currentDefaults.securityLevel;
  const needsAuth = securityLevel === 'authNoPriv' || securityLevel === 'authPriv';
  const needsPriv = securityLevel === 'authPriv';

  return {
    ...form,
    snmp: {
      version: '3',
      community: '',
      username: profile.snmp.username ?? '',
      securityLevel,
      authProtocol: needsAuth ? (profile.snmp.auth_protocol ?? currentDefaults.authProtocol) : '',
      authPassword: needsAuth
        ? (profile.snmp.auth_password ??
          (profile.snmp.auth_password_set ? form.snmp.authPassword : ''))
        : '',
      privProtocol: needsPriv ? (profile.snmp.priv_protocol ?? currentDefaults.privProtocol) : '',
      privPassword: needsPriv
        ? (profile.snmp.priv_password ??
          (profile.snmp.priv_password_set ? form.snmp.privPassword : ''))
        : '',
    },
  };
}
