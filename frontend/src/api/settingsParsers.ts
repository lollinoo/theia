/**
 * Normalizes backend settings payloads into frontend-safe shapes.
 * Keeps API boundary validation close to the transport helpers that consume it.
 */
import { sanitizeDownloadUrl } from '../utils/downloadUrl';
import { recordField, stringField } from './parsers';
import type {
  BridgeConnectorConfigResponse,
  BridgeConnectorDownload,
  BridgeCredentialMetadata,
  BridgeSecretResult,
  HealthRuntime,
  SettingsWithMetadata,
  UserSettingsResponse,
} from './settings';

const defaultBridgePort = 1337;

function optionalStringField(record: Record<string, unknown>, key: string): string | undefined {
  const value = record[key];
  return typeof value === 'string' && value !== '' ? value : undefined;
}

function validBridgePort(value: unknown, fallback: number): number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 1 && value <= 65535
    ? value
    : fallback;
}

// parseBridgeCredentialMetadata normalizes bridge credential metadata safely.
export function parseBridgeCredentialMetadata(value: unknown): BridgeCredentialMetadata {
  const record = recordField(value) ?? {};
  const rotatedAt = optionalStringField(record, 'rotated_at');
  const revokedAt = optionalStringField(record, 'revoked_at');
  const lastUsedAt = optionalStringField(record, 'last_used_at');
  const expiresAt = optionalStringField(record, 'expires_at');
  return {
    id: stringField(record, 'id'),
    secret_prefix: stringField(record, 'secret_prefix'),
    status: stringField(record, 'status'),
    created_at: stringField(record, 'created_at'),
    ...(rotatedAt !== undefined ? { rotated_at: rotatedAt } : {}),
    ...(revokedAt !== undefined ? { revoked_at: revokedAt } : {}),
    ...(lastUsedAt !== undefined ? { last_used_at: lastUsedAt } : {}),
    ...(expiresAt !== undefined ? { expires_at: expiresAt } : {}),
  };
}

// parseUserSettingsResponse validates and normalizes user settings without unchecked assertions.
export function parseUserSettingsResponse(payload: unknown): UserSettingsResponse {
  const record = recordField(payload) ?? {};
  const user = recordField(record.user) ?? {};
  const preferences = recordField(record.preferences) ?? {};
  const bridge = recordField(record.bridge) ?? {};
  const credentialRecord = recordField(bridge.credential);
  const globalBridgePort = validBridgePort(preferences.global_bridge_port, defaultBridgePort);
  const bridgePortOverride =
    preferences.bridge_port_override === null || preferences.bridge_port_override === undefined
      ? null
      : typeof preferences.bridge_port_override === 'number' &&
          Number.isInteger(preferences.bridge_port_override) &&
          preferences.bridge_port_override >= 1 &&
          preferences.bridge_port_override <= 65535
        ? preferences.bridge_port_override
        : null;
  const bridgePort = validBridgePort(
    preferences.bridge_port,
    bridgePortOverride ?? globalBridgePort,
  );
  const lastLoginAt = optionalStringField(user, 'last_login_at');
  const passwordChangedAt = optionalStringField(user, 'password_changed_at');

  return {
    user: {
      id: stringField(user, 'id'),
      username: stringField(user, 'username'),
      email: stringField(user, 'email'),
      display_name: stringField(user, 'display_name'),
      ...(lastLoginAt !== undefined ? { last_login_at: lastLoginAt } : {}),
      ...(passwordChangedAt !== undefined ? { password_changed_at: passwordChangedAt } : {}),
    },
    preferences: {
      timezone: stringField(preferences, 'timezone'),
      locale: stringField(preferences, 'locale'),
      bridge_port: bridgePort,
      global_bridge_port: globalBridgePort,
      bridge_port_override: bridgePortOverride,
    },
    bridge: {
      configured: bridge.configured === true,
      ...(credentialRecord ? { credential: parseBridgeCredentialMetadata(credentialRecord) } : {}),
    },
  };
}

// parseBridgeSecretResult normalizes one-time bridge secret mutation payloads safely.
export function parseBridgeSecretResult(payload: unknown): BridgeSecretResult {
  const record = recordField(payload) ?? {};
  return {
    credential: parseBridgeCredentialMetadata(record.credential),
    secret: stringField(record, 'secret'),
    shown_once: record.shown_once === true,
  };
}

// parseBridgeConnectorDownload accepts complete connector download rows and drops malformed entries.
export function parseBridgeConnectorDownload(value: unknown): BridgeConnectorDownload | null {
  const record = recordField(value);
  if (!record) {
    return null;
  }
  const label = stringField(record, 'label');
  const os = stringField(record, 'os');
  const arch = stringField(record, 'arch');
  const url = sanitizeDownloadUrl(stringField(record, 'url'), '');
  if (!label || !os || !arch || !url) {
    return null;
  }
  return {
    label,
    os,
    arch,
    url,
    available: record.available === true,
  };
}

// parseBridgeConnectorConfig normalizes connector config and filters invalid download options.
export function parseBridgeConnectorConfig(payload: unknown): BridgeConnectorConfigResponse {
  const record = recordField(payload) ?? {};
  const config = recordField(record.config) ?? {};
  const downloads = Array.isArray(record.downloads)
    ? record.downloads.flatMap((item) => {
        const parsed = parseBridgeConnectorDownload(item);
        return parsed ? [parsed] : [];
      })
    : [];
  return { config, downloads };
}

// parseHealthRuntimePayload normalizes deployment environment metadata from health.
export function parseHealthRuntimePayload(payload: unknown): HealthRuntime {
  const record = recordField(payload) ?? {};
  const environment = stringField(record, 'environment');
  if (environment === 'staging' || environment === 'production') {
    return { environment };
  }
  return {
    environment: 'development',
  };
}

// parseSettingsPayload preserves settings strings and secret metadata from the backend envelope.
export function parseSettingsPayload(payload: unknown): SettingsWithMetadata {
  const result: SettingsWithMetadata = { data: {}, secrets: {} };
  const record = recordField(payload);
  if (!record) {
    return result;
  }

  const dataRecord = recordField(record.data);
  if (dataRecord) {
    result.data = Object.fromEntries(
      Object.entries(dataRecord).map(([key, value]) => [
        key,
        typeof value === 'string' ? value : String(value ?? ''),
      ]),
    );
  }

  const meta = recordField(record.meta);
  const secrets = recordField(meta?.secrets);
  if (secrets) {
    result.secrets = Object.fromEntries(
      Object.entries(secrets).flatMap(([key, value]) => {
        const secret = recordField(value);
        if (!secret) {
          return [];
        }
        return [
          [
            key,
            {
              present: secret.present === true,
              redacted: secret.redacted === true,
            },
          ],
        ];
      }),
    );
  }

  return result;
}
