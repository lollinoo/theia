/**
 * Provides frontend API helpers for backup endpoints.
 * Keeps request construction and backend response handling out of UI components.
 */
import {
  type BackupFileContent,
  type BackupJob,
  type BulkBackupRun,
  type BulkOperationStatus,
} from '../types/api';
import {
  parseBackupFileContent,
  parseBackupJob,
  parseBulkBackupRunResponse,
  parseBulkOperationStatus,
} from './backupParsers';
import { ApiHttpError, ValidationError } from './errors';
import { finiteNumberField, recordField } from './parsers';
import {
  type ErrorPayload,
  headersWithCsrf,
  requestJSON,
  requestJSONWithBody,
  throwMappedResponseError,
} from './transport';

// triggerBackup starts a device backup and parses the created job envelope.
export async function triggerBackup(deviceId: string, signal?: AbortSignal): Promise<BackupJob> {
  const response = await requestJSONWithBody(
    `/api/v1/devices/${encodeURIComponent(deviceId)}/backups`,
    'POST',
    undefined,
    { signal },
  );
  return parseBackupJob(recordField(response)?.data);
}

/** Describes the SSH host-key reset response for a device backup target. */
export type SSHHostKeyResetResult = {
  target: string;
  port: number;
  removed: boolean;
};

// resetSSHHostKey removes the remembered SSH host key for a device backup target.
export async function resetSSHHostKey(
  deviceId: string,
  signal?: AbortSignal,
): Promise<SSHHostKeyResetResult> {
  const response = await requestJSONWithBody(
    `/api/v1/devices/${encodeURIComponent(deviceId)}/ssh-host-key/reset`,
    'POST',
    undefined,
    { signal },
  );
  const data = recordField(recordField(response)?.data);
  return {
    target: typeof data?.target === 'string' ? data.target : '',
    port: finiteNumberField(data, 'port'),
    removed: data?.removed === true,
  };
}

// startBulkBackupRun starts a tracked bulk backup run and accepts conflict payloads as current state.
export async function startBulkBackupRun(
  deviceIds: string[],
  signal?: AbortSignal,
): Promise<BulkBackupRun> {
  const payload = await requestBulkJSON(
    '/api/v1/backups/bulk-runs',
    { device_ids: deviceIds },
    'bulk backup',
    { returnConflictPayload: true, signal },
  );
  const run = parseBulkBackupRunResponse(payload);
  if (!run) throw new Error('bulk backup run response is missing');
  return run;
}

// fetchBulkOperationStatus loads backup and download operation capability metadata.
export async function fetchBulkOperationStatus(signal?: AbortSignal): Promise<BulkOperationStatus> {
  const payload = await requestJSON('/api/v1/backups/bulk/status', { signal });
  return parseBulkOperationStatus(payload);
}

// fetchLatestBulkBackupRun returns the current or latest run, preserving null when none exists.
export async function fetchLatestBulkBackupRun(
  signal?: AbortSignal,
): Promise<BulkBackupRun | null> {
  const payload = await requestJSON('/api/v1/backups/bulk-runs/latest', { signal });
  return parseBulkBackupRunResponse(payload);
}

// fetchBulkBackupRun loads one tracked bulk backup run by encoded ID.
export async function fetchBulkBackupRun(
  runId: string,
  signal?: AbortSignal,
): Promise<BulkBackupRun> {
  const payload = await requestJSON(`/api/v1/backups/bulk-runs/${encodeURIComponent(runId)}`, {
    signal,
  });
  const run = parseBulkBackupRunResponse(payload);
  if (!run) throw new Error('bulk backup run not found');
  return run;
}

// cancelBulkBackupRun requests cancellation and parses the updated run state.
export async function cancelBulkBackupRun(
  runId: string,
  signal?: AbortSignal,
): Promise<BulkBackupRun> {
  const payload = await requestBulkJSON(
    `/api/v1/backups/bulk-runs/${encodeURIComponent(runId)}/cancel`,
    {},
    'bulk backup cancel',
    { signal },
  );
  const run = parseBulkBackupRunResponse(payload);
  if (!run) throw new Error('bulk backup run response is missing');
  return run;
}

// pauseBulkBackupRun pauses a tracked run and parses the updated run state.
export async function pauseBulkBackupRun(
  runId: string,
  signal?: AbortSignal,
): Promise<BulkBackupRun> {
  const payload = await requestBulkJSON(
    `/api/v1/backups/bulk-runs/${encodeURIComponent(runId)}/pause`,
    {},
    'bulk backup pause',
    { signal },
  );
  const run = parseBulkBackupRunResponse(payload);
  if (!run) throw new Error('bulk backup run response is missing');
  return run;
}

// resumeBulkBackupRun resumes a tracked run and parses the updated run state.
export async function resumeBulkBackupRun(
  runId: string,
  signal?: AbortSignal,
): Promise<BulkBackupRun> {
  const payload = await requestBulkJSON(
    `/api/v1/backups/bulk-runs/${encodeURIComponent(runId)}/resume`,
    {},
    'bulk backup resume',
    { signal },
  );
  const run = parseBulkBackupRunResponse(payload);
  if (!run) throw new Error('bulk backup run response is missing');
  return run;
}

// fetchBackupJobs loads all backup jobs for a device and preserves empty-list fallback behavior.
export async function fetchBackupJobs(
  deviceId: string,
  signal?: AbortSignal,
): Promise<BackupJob[]> {
  const payload = await requestJSON(`/api/v1/devices/${encodeURIComponent(deviceId)}/backups`, {
    signal,
  });
  const data = recordField(payload)?.data;
  if (!Array.isArray(data)) return [];
  return data.map(parseBackupJob);
}

// fetchBackupJob loads one backup job by encoded ID.
export async function fetchBackupJob(jobId: string, signal?: AbortSignal): Promise<BackupJob> {
  const payload = await requestJSON(`/api/v1/backup-jobs/${encodeURIComponent(jobId)}`, { signal });
  return parseBackupJob(recordField(payload)?.data);
}

// fetchLatestBackupJob returns the latest device backup or null only when no backup exists (404).
export async function fetchLatestBackupJob(
  deviceId: string,
  signal?: AbortSignal,
): Promise<BackupJob | null> {
  try {
    const payload = await requestJSON(
      `/api/v1/devices/${encodeURIComponent(deviceId)}/backups/latest`,
      { signal },
    );
    const data = recordField(recordField(payload)?.data);
    if (!data) {
      return null;
    }
    return parseBackupJob(data);
  } catch (error) {
    if (error instanceof ApiHttpError && error.status === 404) {
      return null;
    }
    throw error;
  }
}

// deleteBackupJob removes one backup job and its files.
export async function deleteBackupJob(jobId: string, signal?: AbortSignal): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/backup-jobs/${encodeURIComponent(jobId)}`,
    'DELETE',
    undefined,
    { signal },
  );
}

// backupFileDownloadUrl builds the direct file download URL with an encoded file ID.
export function backupFileDownloadUrl(fileId: string): string {
  return `/api/v1/backup-files/${encodeURIComponent(fileId)}/download`;
}

// fetchBackupFileContent loads inline content metadata and provides the legacy download URL fallback.
export async function fetchBackupFileContent(
  fileId: string,
  signal?: AbortSignal,
): Promise<BackupFileContent> {
  const payload = await requestJSON(`/api/v1/backup-files/${encodeURIComponent(fileId)}/content`, {
    signal,
  });
  return parseBackupFileContent(recordField(payload)?.data, backupFileDownloadUrl(fileId));
}

/** Describes the bulk download result contract used by the frontend API boundary. */
export type BulkDownloadResult = 'saved' | 'cancelled';

/** Describes the bulk download options contract used by the frontend API boundary. */
export type BulkDownloadOptions = {
  filename?: string;
  signal?: AbortSignal;
};

function sanitizeDownloadFilename(name: string): string {
  return name.replace(/[/\\]/g, '_').trim();
}

function parseContentDispositionFilename(disposition: string): string | undefined {
  const extendedMatch = /filename\*\s*=\s*(?:UTF-8''|utf-8'')([^;\r\n]+)/i.exec(disposition);
  if (extendedMatch?.[1]) {
    try {
      const decoded = decodeURIComponent(extendedMatch[1].trim().replace(/^"(.*)"$/, '$1'));
      const sanitized = sanitizeDownloadFilename(decoded);
      if (sanitized) return sanitized;
    } catch {
      // Fall through to quoted filename parsing.
    }
  }
  const quotedMatch = /filename\s*=\s*"([^"]+)"/i.exec(disposition);
  if (quotedMatch?.[1]) {
    const sanitized = sanitizeDownloadFilename(quotedMatch[1]);
    if (sanitized) return sanitized;
  }
  return undefined;
}

// triggerBulkDownload posts selected devices and streams or downloads the returned ZIP archive.
export async function triggerBulkDownload(
  deviceIds: string[],
  options: BulkDownloadOptions = {},
): Promise<BulkDownloadResult> {
  const suggestedFilename = options.filename ?? defaultBulkDownloadFilename();
  const requestInit: RequestInit = {
    method: 'POST',
    headers: headersWithCsrf({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({ device_ids: deviceIds }),
  };
  if (options.signal !== undefined) {
    requestInit.signal = options.signal;
  }

  const response = await fetch('/api/v1/backups/bulk-download', requestInit);
  if (!response.ok) {
    const payload = (await response.json().catch(() => null)) as ErrorPayload | unknown;
    throwMappedResponseError('/api/v1/backups/bulk-download', response, payload, {
      mapStatusError: ({ status, errorMessage }) => {
        if (status === 413) {
          return new ValidationError(formatBulkLimitMessage(errorMessage));
        }
        return undefined;
      },
    });
  }
  const disposition = response.headers.get('Content-Disposition') ?? '';
  const headerFilename = parseContentDispositionFilename(disposition);
  const filename = options.filename ?? headerFilename ?? suggestedFilename;
  const saveTarget = prepareStreamingSaveTarget(filename);

  return saveDownloadResponse(response, filename, saveTarget);
}

// requestBulkJSON wraps mutating bulk endpoints with CSRF and bulk-specific error mapping.
async function requestBulkJSON(
  path: string,
  body: unknown,
  operation: string,
  options: { returnConflictPayload?: boolean; signal?: AbortSignal } = {},
): Promise<unknown> {
  const requestInit: RequestInit = {
    method: 'POST',
    headers: headersWithCsrf({
      Accept: 'application/json',
      'Content-Type': 'application/json',
    }),
    body: JSON.stringify(body),
  };
  if (options.signal !== undefined) {
    requestInit.signal = options.signal;
  }

  const response = await fetch(path, requestInit);
  const payload = (await response.json().catch(() => null)) as ErrorPayload | unknown;
  if (!response.ok) {
    if (response.status === 409 && options.returnConflictPayload) {
      return payload;
    }
    throwMappedResponseError(path, response, payload, {
      messageLabel: operation,
      mapStatusError: ({ status, errorMessage }) => {
        if (status === 413) {
          return new ValidationError(formatBulkLimitMessage(errorMessage));
        }
        return undefined;
      },
    });
  }
  return payload;
}

// formatBulkLimitMessage converts backend limit errors into user-facing bulk operation messages.
function formatBulkLimitMessage(message: string): string {
  const match =
    /^bulk (backup(?: run)?|download) exceeds (devices|queued jobs|files|bytes) limit: requested (\d+), maximum (\d+)$/i.exec(
      message,
    );
  if (!match) {
    return message;
  }
  const [, operation, limit, requested, maximum] = match;
  const normalizedOperation = operation.toLowerCase().replace(/ run$/, '');
  const normalizedLimit = limit.toLowerCase();
  if (normalizedOperation === 'backup' && normalizedLimit === 'devices') {
    return `Too many devices selected for bulk backup. Maximum ${maximum}, requested ${requested}.`;
  }
  if (normalizedOperation === 'backup' && normalizedLimit === 'queued jobs') {
    return `Too many backup jobs would be queued. Maximum ${maximum}, requested ${requested}.`;
  }
  if (normalizedOperation === 'download' && normalizedLimit === 'devices') {
    return `Too many devices selected for bulk download. Maximum ${maximum}, requested ${requested}.`;
  }
  if (normalizedOperation === 'download' && normalizedLimit === 'files') {
    return `Too many backup files selected for bulk download. Maximum ${maximum}, requested ${requested}.`;
  }
  if (normalizedOperation === 'download' && normalizedLimit === 'bytes') {
    return `Bulk download is too large. Maximum ${maximum} bytes, requested ${requested} bytes.`;
  }
  return message;
}

type SaveFilePicker = (options: {
  suggestedName?: string;
  types?: Array<{
    description: string;
    accept: Record<string, string[]>;
  }>;
}) => Promise<{
  createWritable: () => Promise<WritableStream<Uint8Array>>;
}>;

type StreamingSaveTarget = Promise<{
  createWritable: () => Promise<WritableStream<Uint8Array>>;
} | null> | null;

function isAbortError(error: unknown): boolean {
  return (
    (error instanceof DOMException && error.name === 'AbortError') ||
    (error instanceof Error && error.name === 'AbortError')
  );
}

function isPickerActivationError(error: unknown): boolean {
  const name = error instanceof DOMException || error instanceof Error ? error.name : '';
  return name === 'SecurityError' || name === 'NotAllowedError';
}

// browserSaveFilePicker returns the File System Access picker when the browser provides it.
function browserSaveFilePicker(): SaveFilePicker | undefined {
  const candidate = (globalThis as { showSaveFilePicker?: unknown }).showSaveFilePicker;
  return typeof candidate === 'function' ? (candidate as SaveFilePicker) : undefined;
}

// defaultBulkDownloadFilename builds the legacy timestamped archive filename.
function defaultBulkDownloadFilename(): string {
  return `${new Date().toISOString().replace(/[-:T]/g, '').slice(0, 15)}_THEIA_BACKUPS.zip`;
}

// prepareStreamingSaveTarget opens an optional streaming save target and maps non-abort errors to null fallback.
function prepareStreamingSaveTarget(filename: string): StreamingSaveTarget {
  const saveFilePicker = browserSaveFilePicker();
  if (!saveFilePicker) {
    return null;
  }
  try {
    return saveFilePicker({
      suggestedName: filename,
      types: [
        {
          description: 'ZIP archive',
          accept: { 'application/zip': ['.zip'] },
        },
      ],
    }).catch((error) => {
      if (isAbortError(error)) {
        throw error;
      }
      return null;
    });
  } catch (error) {
    if (isAbortError(error)) {
      return Promise.reject(error);
    }
    return null;
  }
}

// saveDownloadResponse writes the ZIP through streaming save when possible and falls back to blob download.
async function saveDownloadResponse(
  response: Response,
  filename: string,
  saveTarget: StreamingSaveTarget,
): Promise<BulkDownloadResult> {
  if (response.body && saveTarget) {
    try {
      const handle = await saveTarget;
      if (handle) {
        const writable = await handle.createWritable();
        await response.body.pipeTo(writable);
        return 'saved';
      }
    } catch (error) {
      if (isAbortError(error)) {
        await response.body.cancel().catch(() => {});
        return 'cancelled';
      }
      if (isPickerActivationError(error) && !response.bodyUsed) {
        const blob = await response.blob();
        saveBlob(blob, filename);
        return 'saved';
      }
      await response.body.cancel().catch(() => {});
      throw error;
    }
  }

  const blob = await response.blob();
  saveBlob(blob, filename);
  return 'saved';
}

// saveBlob triggers the browser fallback download and defers object URL revocation so downloads start reliably.
function saveBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  window.setTimeout(() => {
    URL.revokeObjectURL(url);
  }, 1000);
}
