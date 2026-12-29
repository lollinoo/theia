/**
 * Normalizes backend backup payloads into frontend-safe shapes.
 * Keeps API boundary validation close to the transport helpers that consume it.
 */
import {
  type BackupFile,
  type BackupFileContent,
  type BackupJob,
  type BackupStatus,
  type BulkBackupRun,
  type BulkBackupRunItem,
  type BulkBackupRunItemStatus,
  type BulkBackupRunStatus,
  type BulkOperationStatus,
} from '../types/api';
import { sanitizeDownloadUrl } from '../utils/downloadUrl';
import { finiteNumberField, recordField } from './parsers';

// parseBackupFile normalizes backup file rows while preserving empty-string and zero defaults.
export function parseBackupFile(value: unknown): BackupFile {
  const data = recordField(value) ?? {};
  return {
    id: typeof data.id === 'string' ? data.id : '',
    job_id: typeof data.job_id === 'string' ? data.job_id : '',
    file_type: typeof data.file_type === 'string' ? data.file_type : '',
    file_name: typeof data.file_name === 'string' ? data.file_name : '',
    file_hash: typeof data.file_hash === 'string' ? data.file_hash : '',
    size_bytes: finiteNumberField(data, 'size_bytes'),
    created_at: typeof data.created_at === 'string' ? data.created_at : '',
  };
}

// parseBackupJob normalizes backup jobs and their nested files.
export function parseBackupJob(value: unknown): BackupJob {
  const data = recordField(value) ?? {};
  const status = typeof data.status === 'string' ? data.status : '';
  const filesRaw = Array.isArray(data.files) ? data.files : [];
  return {
    id: typeof data.id === 'string' ? data.id : '',
    device_id: typeof data.device_id === 'string' ? data.device_id : '',
    status: (['pending', 'running', 'success', 'failed'].includes(status)
      ? status
      : 'pending') as BackupStatus,
    error_message: typeof data.error_message === 'string' ? data.error_message : '',
    error_code: typeof data.error_code === 'string' ? data.error_code : undefined,
    created_at: typeof data.created_at === 'string' ? data.created_at : '',
    files: filesRaw.map(parseBackupFile),
  };
}

const bulkBackupRunStatuses: BulkBackupRunStatus[] = [
  'running',
  'pausing',
  'paused',
  'cancelling',
  'success',
  'partial',
  'failed',
  'cancelled',
];

const bulkBackupRunItemStatuses: BulkBackupRunItemStatus[] = [
  'checking',
  'skipped',
  'active',
  'queued',
  'running',
  'success',
  'failed',
  'cancelled',
];

// parseBulkBackupRunItem normalizes one bulk-run item with the existing checking fallback.
export function parseBulkBackupRunItem(value: unknown): BulkBackupRunItem {
  const data = recordField(value) ?? {};
  const status = typeof data.status === 'string' ? data.status : '';
  return {
    id: typeof data.id === 'string' ? data.id : '',
    run_id: typeof data.run_id === 'string' ? data.run_id : '',
    device_id: typeof data.device_id === 'string' ? data.device_id : '',
    device_name: typeof data.device_name === 'string' ? data.device_name : '',
    status: bulkBackupRunItemStatuses.includes(status as BulkBackupRunItemStatus)
      ? (status as BulkBackupRunItemStatus)
      : 'checking',
    reason: typeof data.reason === 'string' ? data.reason : undefined,
    backup_job_id: typeof data.backup_job_id === 'string' ? data.backup_job_id : undefined,
    file_count: finiteNumberField(data, 'file_count'),
    byte_count: finiteNumberField(data, 'byte_count'),
    created_at: typeof data.created_at === 'string' ? data.created_at : '',
    updated_at: typeof data.updated_at === 'string' ? data.updated_at : '',
    completed_at: typeof data.completed_at === 'string' ? data.completed_at : undefined,
  };
}

// parseBulkBackupRun normalizes bulk-run counters, state, and nested items.
export function parseBulkBackupRun(value: unknown): BulkBackupRun {
  const data = recordField(value) ?? {};
  const status = typeof data.status === 'string' ? data.status : '';
  const items = Array.isArray(data.items) ? data.items : [];
  return {
    id: typeof data.id === 'string' ? data.id : '',
    status: bulkBackupRunStatuses.includes(status as BulkBackupRunStatus)
      ? (status as BulkBackupRunStatus)
      : 'running',
    batch_size: finiteNumberField(data, 'batch_size'),
    total_count: finiteNumberField(data, 'total_count'),
    queued_count: finiteNumberField(data, 'queued_count'),
    running_count: finiteNumberField(data, 'running_count'),
    completed_count: finiteNumberField(data, 'completed_count'),
    success_count: finiteNumberField(data, 'success_count'),
    failed_count: finiteNumberField(data, 'failed_count'),
    skipped_count: finiteNumberField(data, 'skipped_count'),
    cancelled_count: finiteNumberField(data, 'cancelled_count'),
    file_count: finiteNumberField(data, 'file_count'),
    byte_count: finiteNumberField(data, 'byte_count'),
    current_device_id:
      typeof data.current_device_id === 'string' ? data.current_device_id : undefined,
    current_device_name:
      typeof data.current_device_name === 'string' ? data.current_device_name : undefined,
    current_job_id: typeof data.current_job_id === 'string' ? data.current_job_id : undefined,
    error_message: typeof data.error_message === 'string' ? data.error_message : '',
    cancel_requested: data.cancel_requested === true,
    created_by: typeof data.created_by === 'string' ? data.created_by : '',
    created_at: typeof data.created_at === 'string' ? data.created_at : '',
    started_at: typeof data.started_at === 'string' ? data.started_at : undefined,
    completed_at: typeof data.completed_at === 'string' ? data.completed_at : undefined,
    items: items.map(parseBulkBackupRunItem),
  };
}

// parseBulkBackupRunResponse extracts the nullable run payload used by latest and conflict responses.
export function parseBulkBackupRunResponse(payload: unknown): BulkBackupRun | null {
  const data = recordField(recordField(payload)?.data);
  if (!data) return null;
  return parseBulkBackupRun(data);
}

// booleanField reads boolean metadata fields with the existing false fallback.
function booleanField(record: Record<string, unknown> | undefined, key: string): boolean {
  return record?.[key] === true;
}

// parseBulkOperationStatus normalizes bulk backup/download capability metadata.
export function parseBulkOperationStatus(payload: unknown): BulkOperationStatus {
  const payloadRecord = recordField(payload) ?? {};
  const data = recordField(payloadRecord.data) ?? {};
  const bulkBackupRun = recordField(data.bulk_backup_run) ?? {};
  const bulkDownload = recordField(data.bulk_download) ?? {};

  return {
    bulk_backup_run: {
      max_devices: finiteNumberField(bulkBackupRun, 'max_devices'),
      max_queued_jobs: finiteNumberField(bulkBackupRun, 'max_queued_jobs'),
      batch_size: finiteNumberField(bulkBackupRun, 'batch_size'),
      max_active_runs: finiteNumberField(bulkBackupRun, 'max_active_runs'),
      configurable_concurrency: booleanField(bulkBackupRun, 'configurable_concurrency'),
      distributed: booleanField(bulkBackupRun, 'distributed'),
      distributed_max_active_runs: finiteNumberField(bulkBackupRun, 'distributed_max_active_runs'),
      can_pause: booleanField(bulkBackupRun, 'can_pause'),
      can_resume: booleanField(bulkBackupRun, 'can_resume'),
      can_cancel: booleanField(bulkBackupRun, 'can_cancel'),
    },
    bulk_download: {
      max_devices: finiteNumberField(bulkDownload, 'max_devices'),
      max_files: finiteNumberField(bulkDownload, 'max_files'),
      max_bytes: finiteNumberField(bulkDownload, 'max_bytes'),
      max_concurrent_per_actor: finiteNumberField(bulkDownload, 'max_concurrent_per_actor'),
      max_concurrent_global: finiteNumberField(bulkDownload, 'max_concurrent_global'),
      distributed: booleanField(bulkDownload, 'distributed'),
      distributed_max_concurrent_per_actor: finiteNumberField(
        bulkDownload,
        'distributed_max_concurrent_per_actor',
      ),
      distributed_max_concurrent_global: finiteNumberField(
        bulkDownload,
        'distributed_max_concurrent_global',
      ),
    },
  };
}

// parseBackupFileContent normalizes inline content and accepts a caller-provided fallback URL.
export function parseBackupFileContent(
  value: unknown,
  fallbackDownloadUrl: string,
): BackupFileContent {
  const data = recordField(value) ?? {};
  const content = typeof data.content === 'string' ? data.content : '';
  const inline = data.inline !== false;
  const safeFallback = sanitizeDownloadUrl(fallbackDownloadUrl, '');
  const downloadURL = sanitizeDownloadUrl(
    typeof data.download_url === 'string' ? data.download_url : null,
    safeFallback,
  );
  const reason = typeof data.reason === 'string' ? data.reason : undefined;

  return {
    content,
    inline,
    download_url: downloadURL,
    ...(reason ? { reason } : {}),
    size_bytes: finiteNumberField(data, 'size_bytes'),
    max_inline_size_bytes: finiteNumberField(data, 'max_inline_size_bytes'),
  };
}
