/**
 * Normalizes backend instance backup payloads into frontend-safe shapes.
 * Keeps API boundary validation close to the transport helpers that consume it.
 */
import {
  type EncryptionKeyStatus,
  type InstanceBackup,
  type InstanceBackupProgress,
  type InstanceBackupStatus,
  type RestoreReport,
  type RestoreStatus,
  type RestoreStatusPhase,
} from '../types/api';
import { finiteNumberField, recordField } from './parsers';

// parseInstanceBackup normalizes backend backup rows while preserving existing field defaults.
export function parseInstanceBackup(value: unknown): InstanceBackup {
  const data = recordField(value) ?? {};
  const status = typeof data.status === 'string' ? data.status : 'running';
  const trigger = typeof data.trigger === 'string' ? data.trigger : 'manual';
  const progress = parseInstanceBackupProgress(data.progress);
  return {
    id: typeof data.id === 'string' ? data.id : '',
    file_name: typeof data.file_name === 'string' ? data.file_name : '',
    size_bytes: finiteNumberField(data, 'size_bytes'),
    sha256: typeof data.sha256 === 'string' ? data.sha256 : '',
    migration_version: finiteNumberField(data, 'migration_version'),
    status: (['running', 'success', 'failed', 'cancelled'].includes(status)
      ? status
      : 'running') as InstanceBackupStatus,
    error_message: typeof data.error_message === 'string' ? data.error_message : '',
    ...(progress ? { progress } : {}),
    trigger: (trigger === 'scheduled' ? 'scheduled' : 'manual') as 'manual' | 'scheduled',
    created_at: typeof data.created_at === 'string' ? data.created_at : '',
  };
}

// parseInstanceBackupProgress preserves optional progress metadata without requiring complete counters.
export function parseInstanceBackupProgress(value: unknown): InstanceBackupProgress | undefined {
  const record = recordField(value);
  if (!record) return undefined;
  return {
    phase: typeof record.phase === 'string' ? record.phase : '',
    message: typeof record.message === 'string' ? record.message : '',
    current: finiteNumberField(record, 'current'),
    total: finiteNumberField(record, 'total'),
  };
}

// parseRestoreReport normalizes dry-run and restore responses with zero-value defaults.
export function parseRestoreReport(value: unknown): RestoreReport {
  const data = recordField(value) ?? {};
  return {
    valid: typeof data.valid === 'boolean' ? data.valid : false,
    migration_version: finiteNumberField(data, 'migration_version'),
    created_at: typeof data.created_at === 'string' ? data.created_at : '',
    db_size_bytes: finiteNumberField(data, 'db_size_bytes'),
    backup_file_count: finiteNumberField(data, 'backup_file_count'),
    total_size_bytes: finiteNumberField(data, 'total_size_bytes'),
    needs_migration: typeof data.needs_migration === 'boolean' ? data.needs_migration : false,
    current_migration_version: finiteNumberField(data, 'current_migration_version'),
    message: typeof data.message === 'string' ? data.message : '',
  };
}

const restoreStatusPhases: RestoreStatusPhase[] = [
  'validation_passed',
  'staged_restart_pending',
  'startup_restore_detected',
  'applying_postgres',
  'postgres_applied',
  'verifying_keyring',
  'running_credential_rewrap',
  'completed',
  'failed_retryable',
  'failed_operator_action_required',
];

/** Parses restore status for the frontend API boundary. */
export function parseRestoreStatus(data: unknown): RestoreStatus | null {
  const record = recordField(data);
  if (!record) return null;
  const phase = typeof record.phase === 'string' ? record.phase : '';
  return {
    operation_id: typeof record.operation_id === 'string' ? record.operation_id : '',
    phase: (restoreStatusPhases.includes(phase as RestoreStatusPhase)
      ? phase
      : 'validation_passed') as RestoreStatusPhase,
    attempt_count: finiteNumberField(record, 'attempt_count'),
    last_error: typeof record.last_error === 'string' ? record.last_error : '',
    missing_key_id: typeof record.missing_key_id === 'string' ? record.missing_key_id : '',
    created_at: typeof record.created_at === 'string' ? record.created_at : '',
    updated_at: typeof record.updated_at === 'string' ? record.updated_at : '',
  };
}

/** Parses encryption key onboarding status for the frontend API boundary. */
export function parseEncryptionKeyStatus(data: unknown): EncryptionKeyStatus {
  const record = recordField(data);
  if (!record) {
    return { active_key_id: '', key_ids: [], acknowledged: true, managed_by_env: false };
  }
  return {
    active_key_id: typeof record.active_key_id === 'string' ? record.active_key_id : '',
    key_ids: Array.isArray(record.key_ids)
      ? record.key_ids.filter((id): id is string => typeof id === 'string')
      : [],
    acknowledged: typeof record.acknowledged === 'boolean' ? record.acknowledged : true,
    managed_by_env: typeof record.managed_by_env === 'boolean' ? record.managed_by_env : false,
    ...(typeof record.pending_secret === 'string' && record.pending_secret
      ? { pending_secret: record.pending_secret }
      : {}),
    ...(typeof record.env_snippet === 'string' && record.env_snippet
      ? { env_snippet: record.env_snippet }
      : {}),
  };
}
