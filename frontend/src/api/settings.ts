/**
 * Provides frontend API helpers for settings endpoints.
 * Keeps request construction and backend response handling out of UI components.
 */
import {
  parseBridgeConnectorConfig,
  parseBridgeCredentialMetadata,
  parseBridgeSecretResult,
  parseHealthRuntimePayload,
  parseSettingsPayload,
  parseUserSettingsResponse,
} from './settingsParsers';
import { requestJSON, requestJSONWithBody } from './transport';

/** Describes the user settings response contract used by the frontend API boundary. */
export interface UserSettingsResponse {
  user: {
    id: string;
    username: string;
    email: string;
    display_name: string;
    last_login_at?: string;
    password_changed_at?: string;
  };
  preferences: {
    timezone: string;
    locale: string;
    bridge_port: number;
    global_bridge_port: number;
    bridge_port_override: number | null;
  };
  bridge: BridgeSettingsState;
}

/** Describes the bridge credential metadata contract used by the frontend API boundary. */
export interface BridgeCredentialMetadata {
  id: string;
  secret_prefix: string;
  status: string;
  created_at: string;
  rotated_at?: string;
  revoked_at?: string;
  last_used_at?: string;
  expires_at?: string;
}

/** Describes the bridge settings state contract used by the frontend API boundary. */
export interface BridgeSettingsState {
  configured: boolean;
  credential?: BridgeCredentialMetadata;
}

/** Describes the bridge secret result contract used by the frontend API boundary. */
export interface BridgeSecretResult {
  credential: BridgeCredentialMetadata;
  secret: string;
  shown_once: boolean;
}

/** Describes the bridge connector download contract used by the frontend API boundary. */
export interface BridgeConnectorDownload {
  label: string;
  os: string;
  arch: string;
  url: string;
  available: boolean;
}

/** Describes the update user settings payload contract used by the frontend API boundary. */
export interface UpdateUserSettingsPayload {
  display_name?: string;
  username?: string;
  email?: string;
  timezone?: string;
  locale?: string;
  bridge_port?: number;
  bridge_port_override?: number | null;
}

/** Describes the bridge connector config response contract used by the frontend API boundary. */
export interface BridgeConnectorConfigResponse {
  config: Record<string, unknown>;
  downloads: BridgeConnectorDownload[];
}

/** Describes runtime metadata exposed by the health endpoint. */
export interface HealthRuntime {
  environment: 'development' | 'staging' | 'production';
}

/** Describes the setting secret state contract used by the frontend API boundary. */
export interface SettingSecretState {
  present: boolean;
  redacted: boolean;
}

/** Describes the settings with metadata contract used by the frontend API boundary. */
export interface SettingsWithMetadata {
  data: Record<string, string>;
  secrets: Record<string, SettingSecretState>;
}

// fetchUserSettings loads account-scoped settings for the current user.
export async function fetchUserSettings(signal?: AbortSignal): Promise<UserSettingsResponse> {
  return parseUserSettingsResponse(await requestJSON('/api/v1/settings/me', { signal }));
}

// updateUserSettings patches account preferences and bridge overrides.
export async function updateUserSettings(
  payload: UpdateUserSettingsPayload,
  signal?: AbortSignal,
): Promise<UserSettingsResponse> {
  return parseUserSettingsResponse(
    await requestJSONWithBody('/api/v1/settings/me', 'PATCH', payload, { signal }),
  );
}

// generateBridgeSecret creates a bridge credential and returns the one-time secret.
export async function generateBridgeSecret(signal?: AbortSignal): Promise<BridgeSecretResult> {
  return parseBridgeSecretResult(
    await requestJSONWithBody('/api/v1/settings/bridge/secret', 'POST', undefined, { signal }),
  );
}

// rotateBridgeSecret rotates the bridge credential with a persisted audit reason.
export async function rotateBridgeSecret(
  reason = 'rotated by user',
  signal?: AbortSignal,
): Promise<BridgeSecretResult> {
  return parseBridgeSecretResult(
    await requestJSONWithBody(
      '/api/v1/settings/bridge/secret/rotate',
      'POST',
      { reason },
      {
        signal,
      },
    ),
  );
}

// revokeBridgeSecret revokes the bridge credential with a persisted audit reason.
export async function revokeBridgeSecret(
  reason = 'revoked by user',
  signal?: AbortSignal,
): Promise<BridgeCredentialMetadata> {
  return parseBridgeCredentialMetadata(
    await requestJSONWithBody(
      '/api/v1/settings/bridge/secret/revoke',
      'POST',
      { reason },
      {
        signal,
      },
    ),
  );
}

// fetchBridgeConnectorConfig loads connector configuration and available binary downloads.
export async function fetchBridgeConnectorConfig(
  signal?: AbortSignal,
): Promise<BridgeConnectorConfigResponse> {
  return parseBridgeConnectorConfig(
    await requestJSON('/api/v1/settings/bridge/connector/config', { signal }),
  );
}

// fetchHealthRuntime returns deployment environment metadata from the health endpoint.
export async function fetchHealthRuntime(signal?: AbortSignal): Promise<HealthRuntime> {
  const payload = await requestJSON('/api/v1/health', { signal });
  return parseHealthRuntimePayload(payload);
}

let inFlightSettingsRequest: Promise<SettingsWithMetadata> | null = null;

// resetSettingsRequestCacheForTests clears in-flight settings request state for tests.
export function resetSettingsRequestCacheForTests(): void {
  inFlightSettingsRequest = null;
}

// fetchSettingsWithMetadata loads global settings and secret redaction metadata.
export async function fetchSettingsWithMetadata(
  signal?: AbortSignal,
): Promise<SettingsWithMetadata> {
  if (signal !== undefined) {
    const payload = await requestJSON('/api/v1/settings', { signal });
    return parseSettingsPayload(payload);
  }

  if (inFlightSettingsRequest !== null) {
    return inFlightSettingsRequest;
  }

  const request = (async () => {
    const payload = await requestJSON('/api/v1/settings');
    return parseSettingsPayload(payload);
  })();

  inFlightSettingsRequest = request;
  try {
    return await request;
  } finally {
    if (inFlightSettingsRequest === request) {
      inFlightSettingsRequest = null;
    }
  }
}

// fetchSettings preserves the legacy settings-only API by dropping metadata.
export async function fetchSettings(signal?: AbortSignal): Promise<Record<string, string>> {
  const settings = await fetchSettingsWithMetadata(signal);
  return settings.data;
}

// updateSetting stores one global setting value by encoded key.
export async function updateSetting(
  key: string,
  value: string,
  signal?: AbortSignal,
): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/settings/${encodeURIComponent(key)}`,
    'PUT',
    { value },
    { signal },
  );
  inFlightSettingsRequest = null;
}
