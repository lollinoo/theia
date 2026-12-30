/**
 * Renders instance backup manager UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { memo, useCallback, useEffect, useId, useRef, useState } from 'react';
import {
  cancelInstanceBackup,
  createInstanceBackup,
  deleteInstanceBackup,
  fetchInstanceBackups,
  fetchRestoreStatus,
  fetchSettings,
  instanceBackupDownloadUrl,
  restoreInstanceBackup,
  updateSetting,
} from '../api/client';
import {
  RestoreEncryptionKeyRequiredError,
  RestoreOutcomeUnknownError,
  ServerError,
  ValidationError,
} from '../api/errors';
import { useAsyncPolling } from '../hooks/useAsyncPolling';
import { useSettingAutosave } from '../hooks/useSettingAutosave';
import type { InstanceBackup, RestoreReport, RestoreStatus } from '../types/api';
import { formatTimestamp } from '../utils/freshness';
import { validateIntervalAllowlist, validateRetentionCount } from '../utils/validation';
import { ModalDialog } from './ModalDialog';

const statusColors: Record<string, string> = {
  success: 'text-status-up',
  failed: 'text-status-down',
  running: 'text-status-probing',
  cancelled: 'text-on-bg-secondary',
  pending_upload: 'text-status-probing',
};

const statusIcons: Record<string, string> = {
  success: '\u2713', // checkmark
  failed: '\u2717', // X mark
  running: '\u25CF', // filled circle
  cancelled: '\u25CB', // hollow circle
  pending_upload: '\u2191',
};

type InitialLoadSection = 'history' | 'settings' | 'restore';

type RestoreVerificationAttempt = {
  token: number;
  baselineOperationId: string;
  phase: 'pending' | 'unconfirmed';
};

const initialLoadErrorMessages: Record<InitialLoadSection, string> = {
  history: 'Could not load backup history.',
  settings: 'Could not load backup settings.',
  restore: 'Could not load restore status.',
};

function formatByteSize(bytes: number, zeroLabel = '0 B'): string {
  if (bytes === 0) return zeroLabel;
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

/** Renders the InstanceBackupManager component within the UI component boundary. */
export const InstanceBackupManager = memo(function InstanceBackupManager() {
  const [backups, setBackups] = useState<InstanceBackup[]>([]);
  const [loading, setLoading] = useState(true);
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState('');
  const [error, setError] = useState('');
  const [initialLoadErrors, setInitialLoadErrors] = useState<
    Partial<Record<InitialLoadSection, string>>
  >({});
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [cancellingId, setCancellingId] = useState<string | null>(null);
  const [expandedErrorId, setExpandedErrorId] = useState<string | null>(null);
  const confirmTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [restoreFile, setRestoreFile] = useState<File | null>(null);
  const [restoreReport, setRestoreReport] = useState<RestoreReport | null>(null);
  const [restoreError, setRestoreError] = useState('');
  const [restoreStatus, setRestoreStatus] = useState<RestoreStatus | null>(null);
  const [restoreNotice, setRestoreNotice] = useState('');
  const [restoreVerification, setRestoreVerification] = useState<RestoreVerificationAttempt | null>(
    null,
  );
  const restoreVerificationRef = useRef<RestoreVerificationAttempt | null>(null);
  const restoreVerificationTokenRef = useRef(0);
  const restoreReconciliationRequestRef = useRef(0);
  const restoreFlowSeqRef = useRef(0);
  const mountedRef = useRef(false);
  const creatingRequestInFlightRef = useRef(false);
  const deletingIdRef = useRef<string | null>(null);
  const cancellingIdRef = useRef<string | null>(null);
  const [restoreLoading, setRestoreLoading] = useState(false);
  const [restoreConfirmed, setRestoreConfirmed] = useState(false);
  const [showRestoreModal, setShowRestoreModal] = useState(false);
  const [showRestoreKeyModal, setShowRestoreKeyModal] = useState(false);
  const [restoreEncryptionKeys, setRestoreEncryptionKeys] = useState('');
  const [restoreMissingKeyIds, setRestoreMissingKeyIds] = useState<string[]>([]);
  const [restoreKeyError, setRestoreKeyError] = useState('');
  const fileInputRef = useRef<HTMLInputElement>(null);
  const keyFileInputRef = useRef<HTMLInputElement>(null);
  const [scheduleInterval, setScheduleInterval] = useState('0');
  const [retentionCount, setRetentionCount] = useState('5');
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const autosave = useSettingAutosave(updateSetting);
  const scheduleSelectId = useId();
  const retentionInputId = useId();

  const savedSchedule = autosave.states['instance_backup_interval_hours']?.status === 'saved';
  const savedRetention = autosave.states['instance_backup_retention_count']?.status === 'saved';
  const settingSaveError =
    autosave.states['instance_backup_interval_hours']?.error ??
    autosave.states['instance_backup_retention_count']?.error ??
    '';

  const setInitialLoadError = useCallback((section: InitialLoadSection) => {
    setInitialLoadErrors((current) => ({
      ...current,
      [section]: initialLoadErrorMessages[section],
    }));
  }, []);

  const clearInitialLoadError = useCallback((section: InitialLoadSection) => {
    setInitialLoadErrors((current) => {
      if (current[section] === undefined) return current;
      const next = { ...current };
      delete next[section];
      return next;
    });
  }, []);

  const beginRestoreVerification = useCallback((baselineOperationId: string, notice: string) => {
    const attempt = {
      token: ++restoreVerificationTokenRef.current,
      baselineOperationId,
      phase: 'pending' as const,
    };
    restoreReconciliationRequestRef.current += 1;
    restoreVerificationRef.current = attempt;
    setRestoreVerification(attempt);
    setRestoreNotice(notice);
    return attempt;
  }, []);

  const reconcileRestoreStatus = useCallback(
    async (attempt: RestoreVerificationAttempt, afterReconnect: boolean) => {
      const requestToken = ++restoreReconciliationRequestRef.current;
      try {
        const status = await fetchRestoreStatus();
        const currentAttempt = restoreVerificationRef.current;
        if (
          !mountedRef.current ||
          currentAttempt?.token !== attempt.token ||
          requestToken !== restoreReconciliationRequestRef.current
        ) {
          return;
        }

        clearInitialLoadError('restore');
        if (status?.operation_id && status.operation_id !== attempt.baselineOperationId) {
          setRestoreStatus(status);
          restoreVerificationRef.current = null;
          setRestoreVerification(null);
          setRestoreNotice('');
          return;
        }
        if (afterReconnect) {
          const unconfirmedAttempt = { ...currentAttempt, phase: 'unconfirmed' as const };
          restoreVerificationRef.current = unconfirmedAttempt;
          setRestoreVerification(unconfirmedAttempt);
          setRestoreNotice('Restore could not be confirmed. Check backend logs before retrying.');
        }
      } catch {
        // The backend can remain unavailable while the staged restore is applied.
      }
    },
    [clearInitialLoadError],
  );

  const { start: startPolling, stop: stopPolling } = useAsyncPolling({
    intervalMs: 2000,
    poll: fetchInstanceBackups,
    onResult: (data) => {
      setBackups(data);
      clearInitialLoadError('history');
      if (!data.some((backup) => backup.status === 'running')) {
        setCreating(false);
        return false;
      }
    },
  });

  const applyFetchedBackups = useCallback(
    (data: InstanceBackup[]) => {
      setBackups(data);
      clearInitialLoadError('history');
      const hasRunningBackup = data.some((backup) => backup.status === 'running');
      setCreating(hasRunningBackup);
      if (hasRunningBackup) {
        startPolling();
      }
    },
    [clearInitialLoadError, startPolling],
  );

  // Initial load + resume polling if a backup is already running
  useEffect(() => {
    mountedRef.current = true;
    let cancelled = false;
    const backupsRequest = fetchInstanceBackups()
      .then((data) => {
        if (cancelled) return;
        applyFetchedBackups(data);
      })
      .catch(() => {
        if (!cancelled) setInitialLoadError('history');
      });

    const settingsRequest = fetchSettings()
      .then((settings) => {
        if (cancelled) return;
        if (settings['instance_backup_interval_hours'] !== undefined) {
          setScheduleInterval(settings['instance_backup_interval_hours']);
        }
        if (settings['instance_backup_retention_count'] !== undefined) {
          setRetentionCount(settings['instance_backup_retention_count']);
        }
        clearInitialLoadError('settings');
      })
      .catch(() => {
        if (!cancelled) setInitialLoadError('settings');
      });

    const restoreStatusRequestToken = ++restoreReconciliationRequestRef.current;
    const restoreStatusRequest = fetchRestoreStatus()
      .then((status) => {
        if (
          cancelled ||
          restoreStatusRequestToken !== restoreReconciliationRequestRef.current ||
          restoreVerificationRef.current !== null
        ) {
          return;
        }
        setRestoreStatus(status);
        clearInitialLoadError('restore');
      })
      .catch(() => {
        if (!cancelled && restoreStatusRequestToken === restoreReconciliationRequestRef.current) {
          setInitialLoadError('restore');
        }
      });

    void Promise.all([backupsRequest, settingsRequest, restoreStatusRequest]).then(() => {
      if (!cancelled) setLoading(false);
    });
    return () => {
      cancelled = true;
      mountedRef.current = false;
      restoreFlowSeqRef.current += 1;
      stopPolling();
    };
  }, [applyFetchedBackups, clearInitialLoadError, setInitialLoadError, stopPolling]);

  // Re-fetch when backend reconnects (e.g. after restore restart)
  useEffect(() => {
    let cancelled = false;
    const handleReconnect = () => {
      void fetchInstanceBackups()
        .then((data) => {
          if (cancelled) return;
          applyFetchedBackups(data);
        })
        .catch(() => {
          // non-fatal
        });
      const verification = restoreVerificationRef.current;
      if (verification !== null) {
        void reconcileRestoreStatus(verification, true);
      } else {
        const restoreStatusRequestToken = ++restoreReconciliationRequestRef.current;
        void fetchRestoreStatus()
          .then((status) => {
            if (
              cancelled ||
              restoreVerificationRef.current !== null ||
              restoreStatusRequestToken !== restoreReconciliationRequestRef.current
            ) {
              return;
            }
            setRestoreStatus(status);
            clearInitialLoadError('restore');
          })
          .catch(() => {
            // non-fatal
          });
      }
    };
    window.addEventListener('backend-reconnected', handleReconnect);
    return () => {
      cancelled = true;
      window.removeEventListener('backend-reconnected', handleReconnect);
    };
  }, [applyFetchedBackups, clearInitialLoadError, reconcileRestoreStatus]);

  // Cleanup on unmount
  useEffect(() => {
    return () => {
      restoreVerificationRef.current = null;
      restoreReconciliationRequestRef.current += 1;
      restoreFlowSeqRef.current += 1;
      stopPolling();
      if (confirmTimerRef.current) {
        clearTimeout(confirmTimerRef.current);
        confirmTimerRef.current = null;
      }
    };
  }, [stopPolling]);

  function setFieldError(field: string, nextError: string | null) {
    setFieldErrors((prev) => {
      if (nextError) return { ...prev, [field]: nextError };
      const next = { ...prev };
      delete next[field];
      return next;
    });
  }

  function handleScheduleChange(value: string) {
    const err = validateIntervalAllowlist(value);
    if (err) {
      autosave.cancel('instance_backup_interval_hours');
      setFieldError('scheduleInterval', err);
      setScheduleInterval(value);
      return;
    }
    setFieldError('scheduleInterval', null);
    setScheduleInterval(value);
    setError('');
    autosave.save('instance_backup_interval_hours', value, {
      onSuccess: () => clearInitialLoadError('settings'),
    });
  }

  function handleRetentionChange(value: string) {
    const err = validateRetentionCount(value);
    if (err) {
      autosave.cancel('instance_backup_retention_count');
      setFieldError('retentionCount', err);
      setRetentionCount(value);
      return;
    }
    setFieldError('retentionCount', null);
    setRetentionCount(value);
    setError('');
    const num = parseInt(value, 10);
    autosave.save('instance_backup_retention_count', String(num), {
      onSuccess: () => clearInitialLoadError('settings'),
    });
  }

  function formatDuration(totalSeconds: number): string {
    const hours = Math.floor(totalSeconds / 3600);
    const minutes = Math.floor((totalSeconds % 3600) / 60);
    if (hours > 24) {
      const days = Math.floor(hours / 24);
      const remHours = hours % 24;
      return remHours > 0 ? `${days}d ${remHours}h` : `${days}d`;
    }
    if (hours > 0) return minutes > 0 ? `${hours}h ${minutes}m` : `${hours}h`;
    return `${minutes}m`;
  }

  function computeNextBackupText(): string {
    const intervalHours = parseInt(scheduleInterval, 10);
    if (!intervalHours || intervalHours <= 0) return 'Scheduling disabled';

    const lastSuccessful = backups.find((b) => b.status === 'success');
    if (!lastSuccessful) return 'First backup in ~' + formatDuration(intervalHours * 3600);

    const lastTime = new Date(lastSuccessful.created_at).getTime();
    const nextTime = lastTime + intervalHours * 3600 * 1000;
    const nowMs = Date.now();
    const remainingSec = Math.max(0, Math.floor((nextTime - nowMs) / 1000));

    if (remainingSec <= 0) return 'Next backup: soon';
    return 'Next backup: in ~' + formatDuration(remainingSec);
  }

  const handleCreate = async () => {
    if (creating || creatingRequestInFlightRef.current) return;
    creatingRequestInFlightRef.current = true;
    setCreating(true);
    setCreateError('');
    try {
      await createInstanceBackup();
      if (!mountedRef.current) return;
      startPolling();
    } catch (err) {
      if (!mountedRef.current) return;
      if (err instanceof ServerError) {
        const msg = err.correlationId
          ? `Something went wrong (ref: ${err.correlationId})`
          : 'Something went wrong';
        if (msg.includes('409') || msg.toLowerCase().includes('already in progress')) {
          setCreateError('A backup is already in progress.');
        } else {
          setCreateError(msg);
        }
      } else if (err instanceof ValidationError) {
        setCreateError(err.message);
      } else {
        const message = err instanceof Error ? err.message : 'Backup failed';
        if (message.includes('409') || message.toLowerCase().includes('already in progress')) {
          setCreateError('A backup is already in progress.');
        } else {
          setCreateError(message);
        }
      }
      setCreating(false);
    } finally {
      creatingRequestInFlightRef.current = false;
    }
  };

  const handleDeleteClick = (id: string) => {
    if (deletingIdRef.current !== null) return;
    if (confirmDeleteId === id) {
      if (confirmTimerRef.current) {
        clearTimeout(confirmTimerRef.current);
        confirmTimerRef.current = null;
      }
      // Second click -- execute delete
      void handleDelete(id);
      return;
    }
    // First click -- show "Confirm?" for 3 seconds
    setConfirmDeleteId(id);
    if (confirmTimerRef.current) clearTimeout(confirmTimerRef.current);
    confirmTimerRef.current = setTimeout(() => {
      confirmTimerRef.current = null;
      setConfirmDeleteId(null);
    }, 3000);
  };

  const handleDelete = async (id: string) => {
    if (deletingIdRef.current !== null) return;
    deletingIdRef.current = id;
    setDeletingId(id);
    setConfirmDeleteId(null);
    setError('');
    try {
      await deleteInstanceBackup(id);
      if (!mountedRef.current) return;
      setBackups((prev) => prev.filter((b) => b.id !== id));
    } catch (err) {
      if (!mountedRef.current) return;
      setError(
        err instanceof Error && err.message.trim() ? err.message : 'Failed to delete backup.',
      );
    } finally {
      deletingIdRef.current = null;
      if (mountedRef.current) {
        setDeletingId(null);
      }
    }
  };

  const handleCancel = async (id: string) => {
    if (cancellingIdRef.current === id) return;
    cancellingIdRef.current = id;
    setCancellingId(id);
    try {
      const cancelled = await cancelInstanceBackup(id);
      if (!mountedRef.current) return;
      setBackups((prev) => prev.map((backup) => (backup.id === id ? cancelled : backup)));
      setCreating(cancelled.status === 'running');
      startPolling();
    } catch (err) {
      if (!mountedRef.current) return;
      const message = err instanceof Error ? err.message : 'Cancel failed';
      setCreateError(message);
    } finally {
      cancellingIdRef.current = null;
      if (mountedRef.current) {
        setCancellingId(null);
      }
    }
  };

  const handleRestoreClick = () => {
    if (restoreVerificationRef.current?.phase === 'unconfirmed') {
      restoreVerificationRef.current = null;
      setRestoreVerification(null);
      setRestoreNotice('');
    }
    fileInputRef.current?.click();
  };

  const clearRestoreSelection = () => {
    restoreFlowSeqRef.current += 1;
    setRestoreLoading(false);
    setShowRestoreModal(false);
    setShowRestoreKeyModal(false);
    setRestoreError('');
    setRestoreKeyError('');
    setRestoreEncryptionKeys('');
    setRestoreMissingKeyIds([]);
    setRestoreFile(null);
    setRestoreReport(null);
    setRestoreConfirmed(false);
  };

  const handleFileSelected = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    // Reset input so same file can be selected again
    e.target.value = '';

    const flowSeq = ++restoreFlowSeqRef.current;
    setRestoreFile(file);
    setRestoreError('');
    setRestoreLoading(true);
    setRestoreReport(null);
    setRestoreConfirmed(false);
    setShowRestoreKeyModal(false);
    setRestoreEncryptionKeys('');
    setRestoreMissingKeyIds([]);
    setRestoreKeyError('');

    try {
      // Dry-run validation first (D-11)
      const report = await restoreInstanceBackup(file, true);
      if (!mountedRef.current || flowSeq !== restoreFlowSeqRef.current) return;
      setRestoreReport(report);
      setShowRestoreModal(true);
    } catch (err) {
      if (!mountedRef.current || flowSeq !== restoreFlowSeqRef.current) return;
      if (err instanceof RestoreEncryptionKeyRequiredError) {
        setRestoreMissingKeyIds(err.missingKeyIds);
        setRestoreKeyError('');
        setShowRestoreKeyModal(true);
      } else if (err instanceof ServerError) {
        const msg = err.correlationId
          ? `Something went wrong (ref: ${err.correlationId})`
          : 'Something went wrong';
        setRestoreError(msg);
      } else if (err instanceof ValidationError) {
        setRestoreError(err.message);
      } else {
        const message = err instanceof Error ? err.message : 'Validation failed';
        setRestoreError(message);
      }
    } finally {
      if (mountedRef.current && flowSeq === restoreFlowSeqRef.current) {
        setRestoreLoading(false);
      }
    }
  };

  const handleRestoreKeyFileSelected = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    e.target.value = '';
    const flowSeq = restoreFlowSeqRef.current;
    try {
      const content = await file.text();
      if (!mountedRef.current || flowSeq !== restoreFlowSeqRef.current) return;
      setRestoreEncryptionKeys(content.trim());
      setRestoreKeyError('');
    } catch {
      if (!mountedRef.current || flowSeq !== restoreFlowSeqRef.current) return;
      setRestoreKeyError('Could not read the selected key file.');
    }
  };

  const handleRestoreKeySubmit = async () => {
    if (!restoreFile || !restoreEncryptionKeys.trim() || restoreLoading) return;
    const flowSeq = ++restoreFlowSeqRef.current;
    setRestoreLoading(true);
    setRestoreKeyError('');

    try {
      const report = await restoreInstanceBackup(restoreFile, true, restoreEncryptionKeys.trim());
      if (!mountedRef.current || flowSeq !== restoreFlowSeqRef.current) return;
      setShowRestoreKeyModal(false);
      setRestoreReport(report);
      setShowRestoreModal(true);
    } catch (err) {
      if (!mountedRef.current || flowSeq !== restoreFlowSeqRef.current) return;
      if (err instanceof RestoreEncryptionKeyRequiredError) {
        if (err.missingKeyIds.length > 0) {
          setRestoreMissingKeyIds(err.missingKeyIds);
        }
        setRestoreKeyError(err.message);
      } else if (err instanceof ValidationError) {
        setRestoreKeyError(err.message);
      } else {
        setRestoreKeyError(err instanceof Error ? err.message : 'Invalid encryption key');
      }
    } finally {
      if (mountedRef.current && flowSeq === restoreFlowSeqRef.current) {
        setRestoreLoading(false);
      }
    }
  };

  const handleRestoreConfirm = async () => {
    if (!restoreFile || !restoreConfirmed || restoreLoading) return;
    const flowSeq = ++restoreFlowSeqRef.current;
    setRestoreLoading(true);
    setRestoreError('');

    let baselineOperationId: string;
    try {
      const baselineRequestToken = ++restoreReconciliationRequestRef.current;
      const baselineStatus = await fetchRestoreStatus();
      if (!mountedRef.current || flowSeq !== restoreFlowSeqRef.current) return;
      if (baselineRequestToken !== restoreReconciliationRequestRef.current) {
        throw new Error('restore status changed while preparing restore');
      }
      baselineOperationId = baselineStatus?.operation_id ?? '';
      setRestoreStatus(baselineStatus);
      clearInitialLoadError('restore');
    } catch {
      if (!mountedRef.current || flowSeq !== restoreFlowSeqRef.current) return;
      setRestoreError('Could not verify current restore status. Restore was not started.');
      setRestoreLoading(false);
      return;
    }

    try {
      const trimmedKeys = restoreEncryptionKeys.trim();
      if (trimmedKeys) {
        await restoreInstanceBackup(restoreFile, false, trimmedKeys);
      } else {
        await restoreInstanceBackup(restoreFile, false);
      }
      if (!mountedRef.current || flowSeq !== restoreFlowSeqRef.current) return;
      clearRestoreSelection();
      beginRestoreVerification(baselineOperationId, 'Restore staged. Restart pending.');
    } catch (err) {
      if (!mountedRef.current || flowSeq !== restoreFlowSeqRef.current) return;
      if (err instanceof RestoreOutcomeUnknownError) {
        clearRestoreSelection();
        const attempt = beginRestoreVerification(
          baselineOperationId,
          'Connection interrupted during restart. Verifying restore status...',
        );
        void reconcileRestoreStatus(attempt, false);
        return;
      }
      const message = err instanceof Error ? err.message : 'Restore failed';
      setRestoreError(message);
    } finally {
      if (mountedRef.current && flowSeq === restoreFlowSeqRef.current) {
        setRestoreLoading(false);
      }
    }
  };

  const handleRestoreCancel = () => {
    if (restoreLoading) return;
    clearRestoreSelection();
  };

  const restoreStatusMessages = (status: RestoreStatus | null): string[] => {
    if (!status) return [];
    switch (status.phase) {
      case 'staged_restart_pending':
        return ['Restore staged. Restart pending.'];
      case 'startup_restore_detected':
      case 'applying_postgres':
      case 'postgres_applied':
      case 'verifying_keyring':
      case 'running_credential_rewrap':
        return ['Restore applying on startup.'];
      case 'completed':
        return ['Restore completed.'];
      case 'failed_retryable':
        return ['Restore failed but can retry on restart.', status.last_error].filter(Boolean);
      case 'failed_operator_action_required': {
        const keyId = status.missing_key_id || 'unknown';
        return [
          `Restore blocked because key id ${keyId} is missing from THEIA_ENCRYPTION_KEYS.`,
          `Add ${keyId}=<old secret> to THEIA_ENCRYPTION_KEYS, restart, then create and restore-test a fresh backup.`,
        ];
      }
      default:
        return [];
    }
  };

  const restoreMessages = restoreVerification ? [] : restoreStatusMessages(restoreStatus);

  const formatProgress = (backup: InstanceBackup): string => {
    if (!backup.progress) return '';
    const message = backup.progress.message || backup.progress.phase;
    if (!backup.progress.total) return message;
    const percentage = Math.max(
      0,
      Math.min(100, Math.round((backup.progress.current / backup.progress.total) * 100)),
    );
    return message ? `${message} (${percentage}%)` : `${percentage}%`;
  };

  const hasRunning = backups.some((b) => b.status === 'running') || creating;
  const activeError = error || settingSaveError;

  return (
    <div className="space-y-3 transition-colors duration-200">
      {/* HEADER ROW */}
      <div className="flex items-center justify-between">
        <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
          Instance Backups
        </p>
        <div className="flex items-center gap-2">
          {/* Hidden file input for restore */}
          <input
            ref={fileInputRef}
            type="file"
            accept=".tar.gz"
            aria-label="Select instance backup archive"
            className="hidden"
            onChange={(e) => {
              void handleFileSelected(e);
            }}
          />
          <button
            type="button"
            onClick={handleRestoreClick}
            disabled={restoreLoading || hasRunning || restoreVerification?.phase === 'pending'}
            className="flex items-center gap-1 rounded-lg border border-primary/30 bg-transparent px-2.5 py-1 text-xs font-medium text-primary hover:bg-primary/10 disabled:opacity-50 transition-colors"
          >
            {restoreLoading ? (
              <>
                <svg
                  aria-hidden="true"
                  className="w-3.5 h-3.5 animate-spin"
                  fill="none"
                  viewBox="0 0 24 24"
                >
                  <circle
                    className="opacity-25"
                    cx="12"
                    cy="12"
                    r="10"
                    stroke="currentColor"
                    strokeWidth="4"
                  />
                  <path
                    className="opacity-75"
                    fill="currentColor"
                    d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z"
                  />
                </svg>
                Validating...
              </>
            ) : (
              'Restore Backup'
            )}
          </button>
          <button
            type="button"
            onClick={() => {
              void handleCreate();
            }}
            disabled={hasRunning}
            className="flex items-center gap-1 whitespace-nowrap rounded-lg bg-primary px-2.5 py-1 text-xs font-medium text-on-primary hover:bg-primary-hover disabled:opacity-50 transition-colors"
          >
            {creating ? (
              <>
                <svg
                  aria-hidden="true"
                  className="w-3.5 h-3.5 animate-spin"
                  fill="none"
                  viewBox="0 0 24 24"
                >
                  <circle
                    className="opacity-25"
                    cx="12"
                    cy="12"
                    r="10"
                    stroke="currentColor"
                    strokeWidth="4"
                  />
                  <path
                    className="opacity-75"
                    fill="currentColor"
                    d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z"
                  />
                </svg>
                Creating...
              </>
            ) : (
              'Create Backup'
            )}
          </button>
        </div>
      </div>

      {/* SCHEDULE & RETENTION SETTINGS */}
      <div className="rounded-lg bg-surface-high p-3 space-y-3">
        {/* Schedule Interval Dropdown */}
        <div className="space-y-1">
          <div className="flex items-center justify-between">
            <label
              htmlFor={scheduleSelectId}
              className="text-[11px] font-medium text-on-bg-secondary"
            >
              Automatic Backup Schedule
            </label>
            {savedSchedule && <span className="text-[10px] text-status-up font-medium">Saved</span>}
          </div>
          <select
            id={scheduleSelectId}
            value={scheduleInterval}
            onChange={(e) => handleScheduleChange(e.target.value)}
            className="w-full rounded-lg border border-outline-subtle bg-elevated px-2.5 py-1.5 text-xs text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none"
          >
            <option value="0">Disabled</option>
            <option value="6">Every 6 hours</option>
            <option value="12">Every 12 hours</option>
            <option value="24">Every 24 hours</option>
            <option value="48">Every 48 hours</option>
            <option value="168">Every 7 days</option>
          </select>
          {/* Next backup helper text */}
          <p className="text-[10px] text-on-bg-muted">{computeNextBackupText()}</p>
        </div>

        {/* Retention Count Input */}
        <div className="space-y-1">
          <div className="flex items-center justify-between">
            <label
              htmlFor={retentionInputId}
              className="text-[11px] font-medium text-on-bg-secondary"
            >
              Keep last N backups
            </label>
            {savedRetention && (
              <span className="text-[10px] text-status-up font-medium">Saved</span>
            )}
          </div>
          <input
            id={retentionInputId}
            type="number"
            min={1}
            max={365}
            value={retentionCount}
            onChange={(e) => handleRetentionChange(e.target.value)}
            className={`w-full rounded-lg border bg-elevated px-2.5 py-1.5 text-xs text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none${fieldErrors.retentionCount ? ' border-status-down' : ' border-outline-subtle'}`}
          />
          {fieldErrors.retentionCount && (
            <p className="mt-0.5 text-[10px] text-status-down">{fieldErrors.retentionCount}</p>
          )}
        </div>
      </div>

      {/* ERROR MESSAGE */}
      {Object.keys(initialLoadErrors).length > 0 && (
        <div
          role="alert"
          className="rounded-md border border-status-down/20 bg-status-down/5 p-2 text-xs text-status-down"
        >
          {(Object.keys(initialLoadErrorMessages) as InitialLoadSection[]).map((section) =>
            initialLoadErrors[section] ? <p key={section}>{initialLoadErrors[section]}</p> : null,
          )}
        </div>
      )}

      {createError && (
        <div
          role="alert"
          className="rounded-md border border-status-down/20 bg-status-down/5 p-2 text-xs text-status-down"
        >
          {createError}
        </div>
      )}

      {activeError && (
        <div
          role="alert"
          className="rounded-md border border-status-down/20 bg-status-down/5 p-2 text-xs text-status-down"
        >
          {activeError}
        </div>
      )}

      {restoreMessages.length > 0 && (
        <div className="rounded-md border border-outline-subtle bg-surface-high p-2 text-xs text-on-bg-secondary">
          {restoreMessages.map((message) => (
            <p key={message}>{message}</p>
          ))}
        </div>
      )}

      {restoreNotice && (
        <div className="rounded-md border border-outline-subtle bg-surface-high p-2 text-xs text-on-bg-secondary">
          <p>{restoreNotice}</p>
        </div>
      )}

      {/* RESTORE ERROR */}
      {restoreError && !showRestoreModal && (
        <div
          role="alert"
          className="rounded-md border border-status-down/20 bg-status-down/5 p-2 text-xs text-status-down"
        >
          {restoreError}
        </div>
      )}

      {/* LOADING STATE */}
      {loading && <p className="text-xs text-on-bg-secondary">Loading backups...</p>}

      {/* EMPTY STATE */}
      {!loading && initialLoadErrors.history === undefined && backups.length === 0 && (
        <p className="text-xs text-on-bg-secondary">
          No instance backups yet. Create one to back up this Theia Instance and its retained device
          backups.
        </p>
      )}

      {/* BACKUP LIST */}
      {backups.length > 0 && (
        <div className="space-y-1.5">
          {backups.map((backup) => (
            <div key={backup.id} className="rounded-lg bg-surface-high p-2.5 space-y-1">
              {/* Row 1: Status + Filename + Date */}
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 min-w-0 flex-1">
                  <span
                    aria-hidden="true"
                    className={`text-xs font-bold ${statusColors[backup.status] ?? 'text-on-bg-secondary'}`}
                  >
                    {statusIcons[backup.status] ?? '?'}
                  </span>
                  <span className="text-xs text-on-bg font-mono truncate">
                    {backup.file_name || 'Backup in progress...'}
                  </span>
                  {backup.trigger === 'scheduled' && (
                    <span className="shrink-0 rounded bg-primary/10 px-1 py-0.5 text-[9px] font-medium text-primary">
                      scheduled
                    </span>
                  )}
                </div>
                <span className="text-[10px] text-on-bg-secondary font-mono shrink-0">
                  {formatTimestamp(backup.created_at)}
                </span>
              </div>

              {/* Row 2: Size + Actions */}
              <div className="flex items-center justify-between">
                <div className="flex items-center gap-3 text-[10px] text-on-bg-secondary">
                  <span className="font-mono">
                    {backup.status === 'failed'
                      ? '\u2014'
                      : formatByteSize(backup.size_bytes, '\u2014')}
                  </span>
                </div>
                <div className="flex items-center gap-1">
                  {/* Download button -- only for successful backups */}
                  {(backup.status === 'success' || backup.status === 'pending_upload') && (
                    <a
                      href={instanceBackupDownloadUrl(backup.id)}
                      download
                      className="rounded px-2 py-0.5 text-[10px] font-medium text-primary border border-primary/30 hover:bg-primary/10 transition-colors"
                    >
                      Download
                    </a>
                  )}
                  {backup.status === 'running' && (
                    <button
                      type="button"
                      disabled={cancellingId === backup.id}
                      onClick={() => {
                        void handleCancel(backup.id);
                      }}
                      className="rounded px-2 py-0.5 text-[10px] font-medium text-warning border border-warning/30 hover:bg-warning/10 disabled:opacity-40 transition-colors"
                    >
                      Cancel
                    </button>
                  )}
                  {/* Delete button with inline confirm */}
                  <button
                    type="button"
                    onClick={() => handleDeleteClick(backup.id)}
                    disabled={backup.status === 'running' || deletingId !== null}
                    className={`rounded px-2 py-0.5 text-[10px] font-medium transition-colors disabled:opacity-30 ${
                      confirmDeleteId === backup.id
                        ? 'text-white bg-status-down border border-status-down'
                        : 'text-status-down border border-status-down/30 hover:bg-status-down/10'
                    }`}
                  >
                    {confirmDeleteId === backup.id ? 'Confirm?' : 'Delete'}
                  </button>
                </div>
              </div>

              {/* Error message -- expandable on click */}
              {(backup.status === 'failed' || backup.status === 'pending_upload') &&
                backup.error_message && (
                  <button
                    type="button"
                    aria-expanded={expandedErrorId === backup.id}
                    className="block w-full cursor-pointer text-left"
                    onClick={() =>
                      setExpandedErrorId(expandedErrorId === backup.id ? null : backup.id)
                    }
                  >
                    <p
                      className={`text-[10px] text-status-down ${expandedErrorId === backup.id ? '' : 'truncate'}`}
                    >
                      {backup.error_message}
                    </p>
                  </button>
                )}
              {backup.status === 'running' && backup.progress && (
                <div className="text-[10px] text-on-bg-secondary">{formatProgress(backup)}</div>
              )}
            </div>
          ))}
        </div>
      )}

      {/* RESTORE ENCRYPTION KEY MODAL */}
      <ModalDialog
        open={showRestoreKeyModal && restoreFile !== null}
        onClose={handleRestoreCancel}
        titleId="restore-encryption-key-title"
        closeDisabled={restoreLoading}
        panelClassName="mx-4 w-full max-w-md rounded-xl bg-surface-high p-5 shadow-xl space-y-4 outline-none"
      >
        <div className="space-y-1">
          <h3 id="restore-encryption-key-title" className="text-sm font-semibold text-on-bg">
            Encryption Key Required
          </h3>
          <p className="text-xs text-on-bg-secondary">
            This Instance Backup was created with a Recovery Key that is not present on this Theia
            Instance. Enter the backup&apos;s Recovery Key or upload the Recovery File to continue.
          </p>
        </div>

        {restoreMissingKeyIds.length > 0 && (
          <div className="rounded-lg bg-bg/50 p-2.5 text-xs flex items-center justify-between">
            <span className="text-on-bg-secondary">Required Key ID</span>
            <span className="font-mono text-on-bg font-medium">
              {restoreMissingKeyIds.join(', ')}
            </span>
          </div>
        )}

        <div className="space-y-1.5">
          <div className="flex items-center justify-between">
            <label
              htmlFor="restore-encryption-keys-input"
              className="text-[11px] font-medium text-on-bg-secondary"
            >
              Encryption Key or Recovery File Content
            </label>
            <input
              ref={keyFileInputRef}
              type="file"
              accept=".txt,.env"
              aria-label="Select recovery file"
              className="hidden"
              onChange={(e) => {
                void handleRestoreKeyFileSelected(e);
              }}
            />
            <button
              type="button"
              disabled={restoreLoading}
              onClick={() => keyFileInputRef.current?.click()}
              className="text-[11px] font-medium text-primary hover:underline disabled:opacity-50"
            >
              Load .txt file
            </button>
          </div>
          <textarea
            id="restore-encryption-keys-input"
            rows={3}
            value={restoreEncryptionKeys}
            disabled={restoreLoading}
            data-autofocus=""
            onChange={(e) => setRestoreEncryptionKeys(e.target.value)}
            placeholder={
              restoreMissingKeyIds[0]
                ? `${restoreMissingKeyIds[0]}=<secret> or paste recovery file`
                : 'THEIA_ENCRYPTION_KEYS=<id>=<secret> or paste recovery file'
            }
            className="w-full rounded-lg border border-outline-subtle bg-elevated px-2.5 py-1.5 text-xs font-mono text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:opacity-60"
          />
        </div>

        {restoreKeyError && (
          <div
            role="alert"
            className="rounded-md border border-status-down/20 bg-status-down/5 p-2 text-xs text-status-down"
          >
            {restoreKeyError}
          </div>
        )}

        <div className="flex justify-end gap-2">
          <button
            type="button"
            disabled={restoreLoading}
            onClick={handleRestoreCancel}
            className="rounded-lg border border-border px-3 py-1.5 text-xs font-medium text-on-bg-secondary hover:bg-elevated/50 disabled:opacity-50 transition-colors"
          >
            Cancel
          </button>
          <button
            type="button"
            onClick={() => {
              void handleRestoreKeySubmit();
            }}
            disabled={!restoreEncryptionKeys.trim() || restoreLoading}
            className="whitespace-nowrap rounded-lg bg-primary px-3 py-1.5 text-xs font-medium text-on-primary hover:bg-primary-hover disabled:opacity-50 transition-colors"
          >
            {restoreLoading ? 'Validating...' : 'Validate Key & Continue'}
          </button>
        </div>
      </ModalDialog>

      {/* RESTORE CONFIRMATION MODAL */}
      <ModalDialog
        open={showRestoreModal && restoreReport !== null && restoreFile !== null}
        onClose={handleRestoreCancel}
        titleId="confirm-restore-title"
        closeDisabled={restoreLoading}
        panelClassName="mx-4 w-full max-w-md rounded-xl bg-surface-high p-5 shadow-xl space-y-4 outline-none"
      >
        {restoreReport && (
          <>
            <h3 id="confirm-restore-title" className="text-sm font-semibold text-on-bg">
              Confirm Restore
            </h3>

            {/* Manifest details */}
            <div className="space-y-1.5 rounded-lg bg-bg/50 p-3 text-xs">
              <div className="flex justify-between">
                <span className="text-on-bg-secondary">Migration Version</span>
                <span className="font-mono text-on-bg">{restoreReport.migration_version}</span>
              </div>
              <div className="flex justify-between">
                <span className="text-on-bg-secondary">Created</span>
                <span className="font-mono text-on-bg">
                  {formatTimestamp(restoreReport.created_at)}
                </span>
              </div>
              <div className="flex justify-between">
                <span className="text-on-bg-secondary">Database Size</span>
                <span className="font-mono text-on-bg">
                  {formatByteSize(restoreReport.db_size_bytes)}
                </span>
              </div>
              <div className="flex justify-between">
                <span className="text-on-bg-secondary">Backup Files</span>
                <span className="font-mono text-on-bg">{restoreReport.backup_file_count}</span>
              </div>
              {restoreReport.needs_migration && (
                <div className="flex justify-between text-status-probing">
                  <span>Migration Required</span>
                  <span className="font-mono">
                    {restoreReport.migration_version} -&gt;{' '}
                    {restoreReport.current_migration_version}
                  </span>
                </div>
              )}
            </div>

            {/* Warning */}
            <p className="text-xs text-status-down font-medium">
              This Instance Restore will replace your entire Theia Instance and restart the
              application after capturing a Safety Snapshot.
            </p>

            {/* Checkbox (D-12) */}
            <label className="flex items-start gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={restoreConfirmed}
                disabled={restoreLoading}
                onChange={(e) => setRestoreConfirmed(e.target.checked)}
                className="mt-0.5 rounded border-border"
              />
              <span className="text-xs text-on-bg-secondary">
                I understand this will replace all data and restart the application
              </span>
            </label>

            {restoreError && (
              <div
                role="alert"
                className="rounded-md border border-status-down/20 bg-status-down/5 p-2 text-xs text-status-down"
              >
                {restoreError}
              </div>
            )}

            {/* Actions */}
            <div className="flex justify-end gap-2">
              <button
                type="button"
                disabled={restoreLoading}
                data-autofocus=""
                onClick={handleRestoreCancel}
                className="rounded-lg border border-border px-3 py-1.5 text-xs font-medium text-on-bg-secondary hover:bg-elevated/50 disabled:opacity-50 transition-colors"
              >
                Cancel
              </button>
              <button
                type="button"
                onClick={() => {
                  void handleRestoreConfirm();
                }}
                disabled={!restoreConfirmed || restoreLoading}
                className="rounded-lg bg-status-down px-3 py-1.5 text-xs font-medium text-white hover:bg-status-down/90 disabled:opacity-50 transition-colors"
              >
                {restoreLoading ? 'Restoring...' : 'Restore Now'}
              </button>
            </div>
          </>
        )}
      </ModalDialog>
    </div>
  );
});
