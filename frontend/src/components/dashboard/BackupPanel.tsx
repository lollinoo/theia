/**
 * Defines backup panel behavior for the operations dashboard.
 * Keeps table, backup, and device-management responsibilities isolated by module.
 */
import { useCallback, useEffect, useRef, useState } from 'react';
import {
  fetchBackupJob,
  fetchBackupJobs,
  fetchLatestBackupJob,
  resetSSHHostKey,
  triggerBackup,
} from '../../api/client';
import { useAsyncPolling } from '../../hooks/useAsyncPolling';
import type { BackupJob, Device } from '../../types/api';
import { formatTimestamp } from '../../utils/freshness';
import { ConfirmDialog } from '../ConfirmDialog';

interface BackupPanelProps {
  device: Device;
}

interface LatestBackupState {
  deviceId: string;
  latest: BackupJob | null;
  error: string;
}

function isActiveBackupJob(job: BackupJob): boolean {
  return job.status === 'pending' || job.status === 'running';
}

/** Renders the BackupPanel component within the operations dashboard. */
export function BackupPanel({ device }: BackupPanelProps) {
  const [latestState, setLatestState] = useState<LatestBackupState | null>(null);
  const [triggering, setTriggering] = useState(false);
  const [triggerResult, setTriggerResult] = useState<BackupJob | null>(null);
  const [error, setError] = useState('');
  const [hostKeyResetMessage, setHostKeyResetMessage] = useState('');
  const [hostKeyResetError, setHostKeyResetError] = useState('');
  const [resettingHostKey, setResettingHostKey] = useState(false);
  const [confirmResetHostKeyOpen, setConfirmResetHostKeyOpen] = useState(false);

  const mountedRef = useRef(false);
  const pollJobIdRef = useRef<string | null>(null);
  const pollDeviceIdRef = useRef<string | null>(null);
  const latestRequestRef = useRef(0);
  const triggerRequestRef = useRef(0);
  const hostKeyRequestRef = useRef(0);
  const activeDeviceIdRef = useRef(device.id);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const backupSupported = device.backup_supported;

  const loadLatest = useCallback(async () => {
    const requestedDeviceId = device.id;
    if (activeDeviceIdRef.current !== requestedDeviceId) return;
    const requestId = ++latestRequestRef.current;
    try {
      const job = await fetchLatestBackupJob(requestedDeviceId);
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        latestRequestRef.current !== requestId
      ) {
        return;
      }
      setLatestState({ deviceId: requestedDeviceId, latest: job, error: '' });
    } catch (err) {
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        latestRequestRef.current !== requestId
      ) {
        return;
      }
      setLatestState({
        deviceId: requestedDeviceId,
        latest: null,
        error:
          err instanceof Error
            ? `Failed to load latest backup: ${err.message}`
            : 'Failed to load latest backup',
      });
    }
  }, [device.id]);

  const polling = useAsyncPolling({
    intervalMs: 2000,
    poll: async () => {
      if (!pollJobIdRef.current) throw new Error('Missing backup job id');
      return fetchBackupJob(pollJobIdRef.current);
    },
    onResult: (job) => {
      if (!mountedRef.current || activeDeviceIdRef.current !== pollDeviceIdRef.current) {
        return false;
      }
      setTriggerResult(job);
      if (job.status === 'success' || job.status === 'failed') {
        void loadLatest();
        return false;
      }
    },
  });

  const stopPolling = useCallback(() => {
    pollJobIdRef.current = null;
    pollDeviceIdRef.current = null;
    polling.stop();
  }, [polling.stop]);

  const startPolling = useCallback(
    (jobId: string, requestedDeviceId: string) => {
      pollJobIdRef.current = jobId;
      pollDeviceIdRef.current = requestedDeviceId;
      polling.start();
    },
    [polling.start],
  );

  useEffect(() => {
    activeDeviceIdRef.current = device.id;
    setLatestState(null);
    void loadLatest();
    return () => {
      latestRequestRef.current += 1;
    };
  }, [device.id, loadLatest]);

  useEffect(() => {
    let cancelled = false;
    const requestedDeviceId = device.id;
    activeDeviceIdRef.current = requestedDeviceId;
    const triggerSeq = ++triggerRequestRef.current;
    hostKeyRequestRef.current += 1;
    stopPolling();
    setTriggering(false);
    setResettingHostKey(false);
    setConfirmResetHostKeyOpen(false);
    setTriggerResult(null);
    setError('');
    setHostKeyResetMessage('');
    setHostKeyResetError('');

    const loadActiveBackupJob = async () => {
      try {
        const jobs = await fetchBackupJobs(requestedDeviceId);
        if (
          cancelled ||
          !mountedRef.current ||
          activeDeviceIdRef.current !== requestedDeviceId ||
          triggerRequestRef.current !== triggerSeq
        ) {
          return;
        }
        const activeJob = jobs.find(isActiveBackupJob);
        if (!activeJob) return;
        setTriggerResult(activeJob);
        startPolling(activeJob.id, requestedDeviceId);
      } catch {
        // The latest-successful backup section is still useful if active-job loading fails.
      }
    };

    void loadActiveBackupJob();
    return () => {
      cancelled = true;
      stopPolling();
    };
  }, [device.id, startPolling, stopPolling]);

  const handleBackup = async () => {
    if (triggering || activeBackupInProgress) return;
    const requestedDeviceId = device.id;
    const requestSeq = ++triggerRequestRef.current;
    stopPolling();
    setTriggering(true);
    setError('');
    setHostKeyResetMessage('');
    setHostKeyResetError('');
    setTriggerResult(null);
    try {
      const result = await triggerBackup(requestedDeviceId);
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        triggerRequestRef.current !== requestSeq
      ) {
        return;
      }
      setTriggerResult(result);
      startPolling(result.id, requestedDeviceId);
    } catch (err) {
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        triggerRequestRef.current !== requestSeq
      ) {
        return;
      }
      setError(err instanceof Error ? err.message : 'Backup failed');
    } finally {
      if (
        mountedRef.current &&
        activeDeviceIdRef.current === requestedDeviceId &&
        triggerRequestRef.current === requestSeq
      ) {
        setTriggering(false);
      }
    }
  };

  const handleConfirmResetSSHHostKey = async () => {
    if (resettingHostKey) return;
    const requestedDeviceId = device.id;
    const requestSeq = ++hostKeyRequestRef.current;
    setResettingHostKey(true);
    setHostKeyResetMessage('');
    setHostKeyResetError('');
    try {
      await resetSSHHostKey(requestedDeviceId);
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        hostKeyRequestRef.current !== requestSeq
      ) {
        return;
      }
      setConfirmResetHostKeyOpen(false);
      setHostKeyResetMessage('SSH host key reset. Run backup again to trust the new key.');
    } catch (err) {
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        hostKeyRequestRef.current !== requestSeq
      ) {
        return;
      }
      setConfirmResetHostKeyOpen(false);
      setHostKeyResetError(err instanceof Error ? err.message : 'Failed to reset SSH host key');
    } finally {
      if (
        mountedRef.current &&
        activeDeviceIdRef.current === requestedDeviceId &&
        hostKeyRequestRef.current === requestSeq
      ) {
        setResettingHostKey(false);
      }
    }
  };

  const formatSize = (bytes: number) => {
    if (bytes === 0) return '0 B';
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  };

  const currentLatestState = latestState?.deviceId === device.id ? latestState : null;
  const latest = currentLatestState?.latest ?? null;
  const latestError = currentLatestState?.error ?? '';
  const totalSize = latest?.files?.reduce((sum, f) => sum + f.size_bytes, 0) ?? 0;
  const activeBackupInProgress = triggerResult ? isActiveBackupJob(triggerResult) : false;
  const hasHostKeyMismatch =
    triggerResult?.status === 'failed' && triggerResult.error_code === 'ssh_host_key_mismatch';

  return (
    <div className="space-y-4 transition-colors duration-200">
      {/* Device info */}
      <div className="rounded-lg bg-surface-high p-3">
        <div className="text-xs text-on-bg-secondary mb-1">Device</div>
        <div className="text-sm text-on-bg font-medium">
          {device.tags?.display_name || device.sys_name || device.hostname || device.ip}
        </div>
        <div className="text-xs text-on-bg-secondary mt-1">
          {device.vendor} / {device.device_type}
        </div>
      </div>

      {/* Vendor backup support check */}
      {!backupSupported && (
        <div className="rounded-md border border-warning/30 bg-warning/10 p-3 text-xs text-warning">
          Backups are not supported for this device's vendor.
        </div>
      )}

      {/* Backup button */}
      {backupSupported && (
        <>
          <div className="rounded-lg bg-surface-high p-3">
            <div className="text-xs text-on-bg-secondary mb-1.5">Backup creates 4 files:</div>
            <div className="text-[10px] text-on-bg-secondary space-y-0.5">
              <div>Export (default .rsc)</div>
              <div>Export Verbose (.rsc)</div>
              <div>Export Compact (.rsc)</div>
              <div>Binary Backup (.backup)</div>
            </div>
          </div>

          <button
            type="button"
            onClick={() => {
              void handleBackup();
            }}
            disabled={triggering || activeBackupInProgress}
            className="w-full rounded-md bg-primary px-3 py-2.5 text-xs font-medium text-on-primary hover:bg-primary-hover disabled:opacity-50 transition-colors"
          >
            {triggering
              ? 'Starting backup...'
              : activeBackupInProgress
                ? 'Backup in progress...'
                : 'Backup Now'}
          </button>
        </>
      )}

      {/* Trigger result */}
      {triggerResult && (
        <div
          className={`rounded-md border p-3 ${
            triggerResult.status === 'failed'
              ? 'border-status-down/20 bg-status-down/5'
              : triggerResult.status === 'success'
                ? 'border-status-up/20 bg-status-up/5'
                : 'border-primary/20 bg-primary/5'
          }`}
        >
          <div
            className={`text-xs font-medium mb-1 ${
              triggerResult.status === 'failed'
                ? 'text-status-down'
                : triggerResult.status === 'success'
                  ? 'text-status-up'
                  : 'text-primary'
            }`}
          >
            {triggerResult.status === 'pending' && 'Backup queued...'}
            {triggerResult.status === 'running' && 'Backup in progress...'}
            {triggerResult.status === 'success' &&
              `Backup complete — ${triggerResult.files?.length ?? 0} files`}
            {triggerResult.status === 'failed' && 'Backup failed'}
          </div>
          {triggerResult.error_message && (
            <div className="text-[10px] text-on-bg-secondary mt-1">
              {triggerResult.error_message}
            </div>
          )}
          {hasHostKeyMismatch && (
            <div className="mt-3 rounded-md border border-warning/30 bg-warning/10 p-3">
              <div className="text-xs font-medium text-warning">SSH host key changed</div>
              <div className="mt-1 text-[10px] text-on-bg-secondary">
                Reset the saved key only after confirming this device was replaced.
              </div>
              <button
                type="button"
                onClick={() => setConfirmResetHostKeyOpen(true)}
                disabled={resettingHostKey}
                className="mt-2 rounded px-2 py-1 text-[10px] font-medium text-warning border border-warning/40 hover:bg-warning/10 disabled:opacity-50 transition-colors"
              >
                {resettingHostKey ? 'Resetting...' : 'Reset SSH host key'}
              </button>
              {hostKeyResetMessage && (
                <div className="mt-2 text-[10px] text-status-up">{hostKeyResetMessage}</div>
              )}
              {hostKeyResetError && (
                <div role="alert" className="mt-2 text-[10px] text-status-down">
                  {hostKeyResetError}
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {error && (
        <div
          role="alert"
          className="rounded-md border border-status-down/20 bg-status-down/5 p-3 text-xs text-status-down"
        >
          {error}
        </div>
      )}

      {/* Latest backup info */}
      <div>
        <div className="text-xs font-medium text-on-bg-secondary uppercase tracking-[0.12em] mb-2">
          Latest Successful Backup
        </div>
        {latestError ? (
          <div
            role="alert"
            className="rounded-md border border-status-down/20 bg-status-down/5 p-3 text-xs text-status-down"
          >
            {latestError}
          </div>
        ) : latest ? (
          <div className="rounded-lg bg-surface-high p-3 space-y-1.5">
            <div className="flex justify-between text-xs">
              <span className="text-on-bg-secondary">Date</span>
              <span className="text-on-bg font-mono text-[11px]">
                {formatTimestamp(latest.created_at)}
              </span>
            </div>
            <div className="flex justify-between text-xs">
              <span className="text-on-bg-secondary">Files</span>
              <span className="text-on-bg font-mono text-[11px]">
                {latest.files?.length ?? 0} files
              </span>
            </div>
            <div className="flex justify-between text-xs">
              <span className="text-on-bg-secondary">Total Size</span>
              <span className="text-on-bg font-mono text-[11px]">{formatSize(totalSize)}</span>
            </div>
            {latest.error_message && (
              <div className="text-[10px] text-warning mt-1">{latest.error_message}</div>
            )}
          </div>
        ) : (
          <div className="text-xs text-on-bg-secondary">No backups yet</div>
        )}
      </div>

      <ConfirmDialog
        open={confirmResetHostKeyOpen}
        title="Reset SSH host key"
        message="Reset the saved SSH host key for this device? Continue only if the node was intentionally replaced."
        confirmLabel={resettingHostKey ? 'Resetting...' : 'Reset host key'}
        busy={resettingHostKey}
        onConfirm={() => {
          void handleConfirmResetSSHHostKey();
        }}
        onCancel={() => {
          if (!resettingHostKey) {
            setConfirmResetHostKeyOpen(false);
          }
        }}
      />
    </div>
  );
}
