/**
 * Provides frontend API helpers for instance backup endpoints.
 * Keeps request construction and backend response handling out of UI components.
 */
import {
  type EncryptionKeyStatus,
  type InstanceBackup,
  type RestoreReport,
  type RestoreStatus,
} from '../types/api';
import {
  RestoreEncryptionKeyRequiredError,
  RestoreOutcomeUnknownError,
  ValidationError,
} from './errors';
import {
  parseEncryptionKeyStatus,
  parseInstanceBackup,
  parseRestoreReport,
  parseRestoreStatus,
} from './instanceBackupParsers';
import { recordField } from './parsers';
import {
  headersWithCsrf,
  requestJSON,
  requestJSONWithBody,
  throwMappedResponseError,
} from './transport';

// createInstanceBackup starts an instance backup and parses the created backup envelope.
export async function createInstanceBackup(signal?: AbortSignal): Promise<InstanceBackup> {
  const response = await requestJSONWithBody('/api/v1/instance-backups', 'POST', undefined, {
    signal,
  });
  return parseInstanceBackup(recordField(response)?.data);
}

// fetchInstanceBackups loads backup history and preserves the existing empty-list fallback.
export async function fetchInstanceBackups(signal?: AbortSignal): Promise<InstanceBackup[]> {
  const payload = await requestJSON('/api/v1/instance-backups', { signal });
  const data = recordField(payload)?.data;
  if (!Array.isArray(data)) return [];
  return data.map(parseInstanceBackup);
}

// deleteInstanceBackup removes a stored instance backup by encoded identifier.
export async function deleteInstanceBackup(id: string, signal?: AbortSignal): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/instance-backups/${encodeURIComponent(id)}`,
    'DELETE',
    undefined,
    { signal },
  );
}

// cancelInstanceBackup cancels a running backup and parses the updated backup state.
export async function cancelInstanceBackup(
  id: string,
  signal?: AbortSignal,
): Promise<InstanceBackup> {
  const response = await requestJSONWithBody(
    `/api/v1/instance-backups/${encodeURIComponent(id)}/cancel`,
    'POST',
    undefined,
    { signal },
  );
  return parseInstanceBackup(recordField(response)?.data);
}

// instanceBackupDownloadUrl builds the download endpoint while preserving encoded IDs.
export function instanceBackupDownloadUrl(id: string): string {
  return `/api/v1/instance-backups/${encodeURIComponent(id)}/download`;
}

/** Fetches restore status for the frontend API boundary. */
export async function fetchRestoreStatus(signal?: AbortSignal): Promise<RestoreStatus | null> {
  const payload = await requestJSON('/api/v1/instance-backups/restore-status', { signal });
  return parseRestoreStatus(recordField(payload)?.data);
}

/** Fetches the active encryption key status and any pending one-time bootstrap secret. */
export async function fetchEncryptionKeyStatus(signal?: AbortSignal): Promise<EncryptionKeyStatus> {
  const payload = await requestJSON('/api/v1/instance-backups/encryption-key', { signal });
  return parseEncryptionKeyStatus(recordField(payload)?.data);
}

/** Marks the auto-generated bootstrap encryption key as saved so its secret is no longer exposed. */
export async function acknowledgeEncryptionKey(signal?: AbortSignal): Promise<EncryptionKeyStatus> {
  const payload = await requestJSONWithBody(
    '/api/v1/instance-backups/encryption-key/acknowledge',
    'POST',
    undefined,
    { signal },
  );
  return parseEncryptionKeyStatus(recordField(payload)?.data);
}

// restoreInstanceBackup uploads an archive through multipart form data and parses the restore report.
export async function restoreInstanceBackup(
  file: File,
  dryRun: boolean,
  encryptionKeys?: string,
  signal?: AbortSignal,
): Promise<RestoreReport> {
  const formData = new FormData();
  formData.append('file', file);

  const url = dryRun
    ? '/api/v1/instance-backups/restore?dry_run=true'
    : '/api/v1/instance-backups/restore';

  const trimmedKeys = encryptionKeys?.trim();
  const extraHeaders: Record<string, string> = trimmedKeys
    ? { 'X-Theia-Encryption-Keys': trimmedKeys }
    : {};

  const requestInit: RequestInit = {
    method: 'POST',
    headers: headersWithCsrf(extraHeaders),
    body: formData,
    // Do NOT set Content-Type - browser sets multipart boundary automatically
  };
  if (signal !== undefined) {
    requestInit.signal = signal;
  }

  let response: Response;
  try {
    response = await fetch(url, requestInit);
  } catch (error) {
    if (!dryRun && error instanceof TypeError) {
      throw new RestoreOutcomeUnknownError();
    }
    throw error;
  }

  if (!dryRun && [502, 503, 504].includes(response.status)) {
    throw new RestoreOutcomeUnknownError();
  }

  const payload = await response.json().catch(() => null);

  if (!response.ok) {
    const record = recordField(payload);
    throwMappedResponseError(url, response, payload, {
      mapStatusError: ({ status, errorMessage }) => {
        if (status === 400 && record?.requires_encryption_key === true) {
          const missingKeyIds = Array.isArray(record.missing_key_ids)
            ? record.missing_key_ids.filter((id): id is string => typeof id === 'string')
            : [];
          return new RestoreEncryptionKeyRequiredError(errorMessage, missingKeyIds);
        }
        return undefined;
      },
    });
  }

  const data = recordField(recordField(payload)?.data);
  if (!data) {
    throw new ValidationError('Invalid restore report response');
  }
  return parseRestoreReport(data);
}
