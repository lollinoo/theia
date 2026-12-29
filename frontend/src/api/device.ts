/**
 * Provides frontend API helpers for device endpoints.
 * Keeps request construction and backend response handling out of UI components.
 */
import {
  type Device,
  type DeviceAddressRole,
  type DeviceCredentialProfile,
  type InterfaceInfo,
  type Link,
  parseDeviceCredentialProfilesResponse,
  parseDevicesResponse,
  parseInterfacesResponse,
  parseLinksResponse,
  type TopologyDiscoveryMode,
} from '../types/api';
import { invalidateCanvasBootstrapCache } from './canvas';
import { finiteNumberField, recordField } from './parsers';
import { requestJSON, requestJSONWithBody } from './transport';

/** Describes the bridge launch request response contract used by the frontend API boundary. */
export interface BridgeLaunchRequestResponse {
  launch_token: string;
  expires_at?: string;
}

/** Describes the snmppayload contract used by the frontend API boundary. */
export interface SNMPPayload {
  version: string;
  community?: string;
  // SNMPv3 fields
  username?: string;
  auth_protocol?: string;
  auth_password?: string;
  priv_protocol?: string;
  priv_password?: string;
  security_level?: string;
}

/** Describes one device address submitted to the backend from editable forms. */
export interface DeviceAddressPayload {
  address: string;
  label?: string;
  role?: DeviceAddressRole;
  is_primary?: boolean;
  priority?: number;
  probe_ports?: number[] | null;
}

/** Describes one address reachability probe result returned by the backend. */
export interface DeviceAddressProbePortResult {
  port: number;
  reachable: boolean;
  error: string;
}

export interface DeviceAddressReachabilityResult {
  address_id: string;
  address: string;
  role: DeviceAddressRole;
  label: string;
  is_primary: boolean;
  probe_ports: number[];
  reachable_ports: DeviceAddressProbePortResult[];
  reachable: boolean;
  error: string;
}

/** Describes the create device payload contract used by the frontend API boundary. */
export interface CreateDevicePayload {
  hostname: string;
  ip?: string;
  addresses?: DeviceAddressPayload[];
  probe_ports?: number[] | null;
  notes?: string | null;
  device_type?: string;
  snmp?: SNMPPayload;
  tags?: Record<string, string>;
  vendor?: string;
  metrics_source?: string;
  prometheus_label_name?: string;
  prometheus_label_value?: string;
  topology_discovery_mode?: TopologyDiscoveryMode;
  area_ids?: string[];
  skip_primary_map_membership?: boolean;
}

function isDeviceAddressRole(value: unknown): value is DeviceAddressRole {
  return (
    value === 'primary' ||
    value === 'management' ||
    value === 'backup' ||
    value === 'monitoring' ||
    value === 'other'
  );
}

function isIntegerArray(value: unknown): value is number[] {
  return Array.isArray(value) && value.every((item) => Number.isInteger(item));
}

function isAddressProbePortResult(value: unknown): value is DeviceAddressProbePortResult {
  const record = recordField(value);
  return (
    record !== undefined &&
    typeof record.port === 'number' &&
    Number.isInteger(record.port) &&
    typeof record.reachable === 'boolean' &&
    typeof record.error === 'string'
  );
}

function isAddressProbePortResults(value: unknown): value is DeviceAddressProbePortResult[] {
  return Array.isArray(value) && value.every(isAddressProbePortResult);
}

function isDeviceAddressReachabilityResult(
  value: unknown,
): value is DeviceAddressReachabilityResult {
  const record = recordField(value);
  return (
    record !== undefined &&
    typeof record.address_id === 'string' &&
    typeof record.address === 'string' &&
    isDeviceAddressRole(record.role) &&
    typeof record.label === 'string' &&
    typeof record.is_primary === 'boolean' &&
    isIntegerArray(record.probe_ports) &&
    isAddressProbePortResults(record.reachable_ports) &&
    typeof record.reachable === 'boolean' &&
    typeof record.error === 'string'
  );
}

// fetchDevices loads all devices while preserving typed transport errors.
export async function fetchDevices(signal?: AbortSignal): Promise<Device[]> {
  return parseDevicesResponse(await requestJSON('/api/v1/devices', { signal }));
}

// fetchOrphanDevices loads devices that are not assigned to a canvas area.
export async function fetchOrphanDevices(signal?: AbortSignal): Promise<Device[]> {
  return parseDevicesResponse(await requestJSON('/api/v1/devices/orphans', { signal }));
}

// fetchLinks loads topology links while preserving typed transport errors.
export async function fetchLinks(signal?: AbortSignal): Promise<Link[]> {
  return parseLinksResponse(await requestJSON('/api/v1/links', { signal }));
}

function parseSingleDeviceEnvelope(
  response: unknown,
  invalidMessage: string,
  emptyMessage: string,
): Device {
  const data = recordField(response)?.data;
  if (!data) {
    throw new Error(invalidMessage);
  }
  const devices = parseDevicesResponse({ data: [data] });
  if (devices.length === 0) {
    throw new Error(emptyMessage);
  }
  return devices[0];
}

// createDevice creates a device and unwraps the single returned resource from the API envelope.
export async function createDevice(
  payload: CreateDevicePayload,
  signal?: AbortSignal,
): Promise<Device> {
  const response = await requestJSONWithBody('/api/v1/devices', 'POST', payload, { signal });
  invalidateCanvasBootstrapCache();
  return parseSingleDeviceEnvelope(
    response,
    'Invalid create device response',
    'No device returned from create',
  );
}

// updateDevice replaces editable device metadata and unwraps the single returned resource.
export async function updateDevice(
  id: string,
  payload: Partial<{
    hostname: string;
    ip: string;
    addresses: DeviceAddressPayload[];
    probe_ports: number[] | null;
    notes: string | null;
    snmp: SNMPPayload;
    tags: Record<string, string>;
    vendor: string;
    metrics_source: string;
    prometheus_label_name: string;
    prometheus_label_value: string;
    topology_discovery_mode: TopologyDiscoveryMode;
    poll_interval_override: number | null;
    polling_enabled: boolean;
    area_ids: string[];
  }>,
  signal?: AbortSignal,
): Promise<Device> {
  const response = await requestJSONWithBody(
    `/api/v1/devices/${encodeURIComponent(id)}`,
    'PUT',
    payload,
    { signal },
  );
  invalidateCanvasBootstrapCache();
  return parseSingleDeviceEnvelope(
    response,
    'Invalid update device response',
    'No device returned from update',
  );
}

// deleteDevice removes one device by ID.
export async function deleteDevice(id: string, signal?: AbortSignal): Promise<void> {
  await requestJSONWithBody(`/api/v1/devices/${encodeURIComponent(id)}`, 'DELETE', undefined, {
    signal,
  });
  invalidateCanvasBootstrapCache();
}

// runTopologyDiscovery triggers backend topology discovery for one device.
export async function runTopologyDiscovery(id: string, signal?: AbortSignal): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/devices/${encodeURIComponent(id)}/topology-discovery`,
    'POST',
    undefined,
    { signal },
  );
  invalidateCanvasBootstrapCache();
}

// checkDeviceAddressReachability asks the backend to probe all saved addresses for one device.
export async function checkDeviceAddressReachability(
  id: string,
  signal?: AbortSignal,
): Promise<DeviceAddressReachabilityResult[]> {
  const response = await requestJSONWithBody(
    `/api/v1/devices/${encodeURIComponent(id)}/addresses/reachability`,
    'POST',
    undefined,
    { signal },
  );
  const data = recordField(response)?.data;
  return Array.isArray(data) ? data.filter(isDeviceAddressReachabilityResult) : [];
}

// fetchDeviceInterfaces loads interface telemetry metadata for one device.
export async function fetchDeviceInterfaces(
  deviceId: string,
  signal?: AbortSignal,
): Promise<InterfaceInfo[]> {
  return parseInterfacesResponse(
    await requestJSON(`/api/v1/devices/${encodeURIComponent(deviceId)}/interfaces`, { signal }),
  );
}

function parseSingleLinkEnvelope(response: unknown, invalidMessage: string): Link {
  const record = recordField(recordField(response)?.data);
  if (!record) {
    throw new Error(invalidMessage);
  }
  return {
    id: typeof record.id === 'string' ? record.id : '',
    source_device_id: typeof record.source_device_id === 'string' ? record.source_device_id : '',
    source_if_name: typeof record.source_if_name === 'string' ? record.source_if_name : '',
    target_device_id: typeof record.target_device_id === 'string' ? record.target_device_id : '',
    target_if_name: typeof record.target_if_name === 'string' ? record.target_if_name : '',
    discovery_protocol:
      typeof record.discovery_protocol === 'string' ? record.discovery_protocol : 'manual',
    source_if_speed: finiteNumberField(record, 'source_if_speed'),
    source_if_oper_status:
      typeof record.source_if_oper_status === 'string' ? record.source_if_oper_status : '',
    target_if_speed: finiteNumberField(record, 'target_if_speed'),
    target_if_oper_status:
      typeof record.target_if_oper_status === 'string' ? record.target_if_oper_status : '',
  };
}

// createLink creates a manual topology link and preserves legacy field defaults.
export async function createLink(
  payload: {
    source_device_id: string;
    source_if_name: string;
    target_device_id: string;
    target_if_name: string;
    migration_source?: 'browser_localstorage';
  },
  signal?: AbortSignal,
): Promise<Link> {
  const response = await requestJSONWithBody('/api/v1/links', 'POST', payload, { signal });
  invalidateCanvasBootstrapCache();
  return parseSingleLinkEnvelope(response, 'Invalid create link response');
}

// updateLink replaces manual link endpoints and preserves legacy field defaults.
export async function updateLink(
  id: string,
  payload: { source_if_name: string; target_if_name: string },
  signal?: AbortSignal,
): Promise<Link> {
  const response = await requestJSONWithBody(
    `/api/v1/links/${encodeURIComponent(id)}`,
    'PUT',
    payload,
    { signal },
  );
  invalidateCanvasBootstrapCache();
  return parseSingleLinkEnvelope(response, 'Invalid update link response');
}

// deleteLink removes one topology link by ID.
export async function deleteLink(id: string, signal?: AbortSignal): Promise<void> {
  await requestJSONWithBody(`/api/v1/links/${encodeURIComponent(id)}`, 'DELETE', undefined, {
    signal,
  });
  invalidateCanvasBootstrapCache();
}

// testSNMPConnection runs the backend SNMP connectivity probe for one device.
export async function testSNMPConnection(
  deviceId: string,
  signal?: AbortSignal,
): Promise<{
  success: boolean;
  sys_name?: string;
  sys_descr?: string;
  error?: string;
  target_ip?: string;
  snmp_version?: string;
}> {
  const response = await requestJSONWithBody(
    `/api/v1/devices/${encodeURIComponent(deviceId)}/snmp-test`,
    'POST',
    undefined,
    { signal },
  );
  const data = recordField(response) ?? {};
  return {
    success: data.success === true,
    sys_name: typeof data.sys_name === 'string' ? data.sys_name : undefined,
    sys_descr: typeof data.sys_descr === 'string' ? data.sys_descr : undefined,
    error: typeof data.error === 'string' ? data.error : undefined,
    target_ip: typeof data.target_ip === 'string' ? data.target_ip : undefined,
    snmp_version: typeof data.snmp_version === 'string' ? data.snmp_version : undefined,
  };
}

// fetchDeviceCredentialProfiles loads credential assignments for one device.
export async function fetchDeviceCredentialProfiles(
  deviceId: string,
  signal?: AbortSignal,
): Promise<DeviceCredentialProfile[]> {
  const payload = await requestJSON(
    `/api/v1/devices/${encodeURIComponent(deviceId)}/credential-profiles`,
    { signal },
  );
  return parseDeviceCredentialProfilesResponse(payload);
}

// assignCredentialProfile assigns an existing credential profile to one device.
export async function assignCredentialProfile(
  deviceId: string,
  profileId: string,
  signal?: AbortSignal,
): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/devices/${encodeURIComponent(deviceId)}/credential-profiles`,
    'POST',
    { profile_id: profileId },
    { signal },
  );
}

// unassignCredentialProfile removes one credential profile assignment from a device.
export async function unassignCredentialProfile(
  deviceId: string,
  profileId: string,
  signal?: AbortSignal,
): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/devices/${encodeURIComponent(deviceId)}/credential-profiles/${encodeURIComponent(profileId)}`,
    'DELETE',
    undefined,
    { signal },
  );
}

// setWinBoxProfile assigns the WinBox credential profile for one device.
export async function setWinBoxProfile(
  deviceId: string,
  profileId: string,
  signal?: AbortSignal,
): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/devices/${encodeURIComponent(deviceId)}/winbox-profile`,
    'PUT',
    { profile_id: profileId },
    { signal },
  );
}

// clearWinBoxProfile removes the WinBox credential profile for one device.
export async function clearWinBoxProfile(deviceId: string, signal?: AbortSignal): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/devices/${encodeURIComponent(deviceId)}/winbox-profile`,
    'DELETE',
    undefined,
    { signal },
  );
}

// createBridgeLaunchRequest creates a short-lived bridge launch token for one device.
export async function createBridgeLaunchRequest(
  deviceId: string,
  signal?: AbortSignal,
): Promise<BridgeLaunchRequestResponse> {
  const payload = await requestJSONWithBody(
    `/api/v1/bridge/launch-requests/${encodeURIComponent(deviceId)}`,
    'POST',
    undefined,
    { signal },
  );
  const p = recordField(payload);
  if (typeof p?.launch_token !== 'string' || p.launch_token === '') {
    throw new Error('invalid bridge launch response');
  }
  return {
    launch_token: p.launch_token,
    expires_at: typeof p.expires_at === 'string' ? p.expires_at : undefined,
  };
}

/** Describes the backend SSH credential probe result for one device. */
export type SSHConnectionTestResult = {
  success: boolean;
  error?: string;
  error_code?: string;
};

// testSSHConnection runs the backend SSH credential probe for one device.
export async function testSSHConnection(
  deviceId: string,
  signal?: AbortSignal,
): Promise<SSHConnectionTestResult> {
  const response = await requestJSONWithBody(
    `/api/v1/devices/${encodeURIComponent(deviceId)}/ssh-credentials/test`,
    'POST',
    undefined,
    { signal },
  );
  const data = recordField(response) ?? {};
  return {
    success: data.success === true,
    error: typeof data.error === 'string' ? data.error : undefined,
    error_code: typeof data.error_code === 'string' ? data.error_code : undefined,
  };
}
