/**
 * Defines backup history table behavior for the operations dashboard.
 * Keeps table, backup, and device-management responsibilities isolated by module.
 */
import { useCallback, useEffect, useRef, useState } from 'react';
import { backupFileDownloadUrl, deleteBackupJob, fetchBackupJobs } from '../../api/client';
import { useAsyncPolling } from '../../hooks/useAsyncPolling';
import type { BackupJob } from '../../types/api';
import { formatTimestamp } from '../../utils/freshness';
import { ConfirmDialog } from '../ConfirmDialog';

interface BackupHistoryTableProps {
  deviceId: string;
  onViewConfig: () => void;
}

const statusColors: Record<string, string> = {
  success: 'text-status-up',
  failed: 'text-status-down',
  running: 'text-status-probing',
  pending: 'text-on-bg-secondary',
};

/** Renders the BackupHistoryTable component within the operations dashboard. */
export function BackupHistoryTable({ deviceId, onViewConfig }: BackupHistoryTableProps) {
  const [jobs, setJobs] = useState<BackupJob[]>([]);
  const [loading, setLoading] = useState(true);
  const [expandedJob, setExpandedJob] = useState<string | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<BackupJob | null>(null);
  const [deletingId, setDeletingId] = useState<string | null>(null);

  const mountedRef = useRef(false);
  const activeDeviceIdRef = useRef(deviceId);
  const loadRequestSeqRef = useRef(0);
  const deleteRequestSeqRef = useRef(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const pollLoad = useCallback(async () => {
    const requestedDeviceId = deviceId;
    const data = await fetchBackupJobs(requestedDeviceId);
    return { requestedDeviceId, data };
  }, [deviceId]);

  const polling = useAsyncPolling({
    intervalMs: 2000,
    poll: pollLoad,
    onResult: ({ requestedDeviceId, data }) => {
      if (!mountedRef.current || activeDeviceIdRef.current !== requestedDeviceId) {
        return false;
      }
      setJobs(data);
      setLoadError(null);
    },
    onError: (error) => {
      if (mountedRef.current && activeDeviceIdRef.current === deviceId) {
        setLoadError(error instanceof Error ? error.message : 'Failed to refresh backup history');
      }
    },
  });

  useEffect(() => {
    let cancelled = false;
    const requestedDeviceId = deviceId;
    activeDeviceIdRef.current = requestedDeviceId;
    const requestSeq = ++loadRequestSeqRef.current;
    deleteRequestSeqRef.current += 1;
    polling.stop();
    setLoading(true);
    setJobs([]);
    setExpandedJob(null);
    setLoadError(null);
    setDeleteError(null);
    setDeleteTarget(null);
    setDeletingId(null);

    void fetchBackupJobs(requestedDeviceId)
      .then((data) => {
        if (
          cancelled ||
          !mountedRef.current ||
          activeDeviceIdRef.current !== requestedDeviceId ||
          loadRequestSeqRef.current !== requestSeq
        ) {
          return;
        }
        setJobs(data);
        setLoadError(null);
      })
      .catch((error: unknown) => {
        if (
          cancelled ||
          !mountedRef.current ||
          activeDeviceIdRef.current !== requestedDeviceId ||
          loadRequestSeqRef.current !== requestSeq
        ) {
          return;
        }
        setLoadError(error instanceof Error ? error.message : 'Failed to load backup history');
      })
      .finally(() => {
        if (
          !cancelled &&
          mountedRef.current &&
          activeDeviceIdRef.current === requestedDeviceId &&
          loadRequestSeqRef.current === requestSeq
        ) {
          setLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [deviceId, polling.stop]);

  // Poll while any job is pending/running
  const hasActive = jobs.some((job) => job.status === 'pending' || job.status === 'running');
  useEffect(() => {
    if (hasActive) polling.start();
    else polling.stop();
    return polling.stop;
  }, [deviceId, hasActive, polling.start, polling.stop]);

  const handleConfirmDelete = async () => {
    if (!deleteTarget || deletingId !== null) return;
    const jobId = deleteTarget.id;
    const requestedDeviceId = deviceId;
    const requestSeq = ++deleteRequestSeqRef.current;
    setDeletingId(jobId);
    setDeleteError(null);
    try {
      await deleteBackupJob(jobId);
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        deleteRequestSeqRef.current !== requestSeq
      ) {
        return;
      }
      setJobs((prev) => prev.filter((j) => j.id !== jobId));
      setExpandedJob((prev) => (prev === jobId ? null : prev));
      setDeleteTarget(null);
    } catch (err) {
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        deleteRequestSeqRef.current !== requestSeq
      ) {
        return;
      }
      setDeleteError(err instanceof Error ? err.message : 'Failed to delete device backup');
      setDeleteTarget(null);
    } finally {
      if (
        mountedRef.current &&
        activeDeviceIdRef.current === requestedDeviceId &&
        deleteRequestSeqRef.current === requestSeq
      ) {
        setDeletingId(null);
      }
    }
  };

  const formatSize = (bytes: number) => {
    if (bytes === 0) return '-';
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  };

  if (loading) {
    return <div className="text-xs text-on-bg-secondary">Loading...</div>;
  }

  if (jobs.length === 0) {
    if (loadError) {
      return (
        <div
          role="alert"
          className="rounded-md border border-status-down/20 bg-status-down/5 p-3 text-xs text-status-down"
        >
          {loadError}
        </div>
      );
    }
    return <div className="text-xs text-on-bg-secondary">No backups found</div>;
  }

  return (
    <div className="space-y-2 transition-colors duration-200">
      {loadError && (
        <div
          role="alert"
          className="rounded-md border border-status-down/20 bg-status-down/5 p-2.5 text-xs text-status-down"
        >
          {loadError}
        </div>
      )}
      {deleteError && (
        <div
          role="alert"
          className="rounded-md border border-status-down/20 bg-status-down/5 p-2.5 text-xs text-status-down"
        >
          {deleteError}
        </div>
      )}
      {jobs.map((job) => {
        const fileCount = job.files?.length ?? 0;
        const totalSize = job.files?.reduce((sum, f) => sum + f.size_bytes, 0) ?? 0;
        const isExpanded = expandedJob === job.id;
        const isDeletingThis = deletingId === job.id;

        return (
          <div key={job.id} className="rounded-lg bg-surface-high overflow-hidden">
            {/* Job summary row */}
            <button
              type="button"
              aria-expanded={isExpanded}
              className="w-full p-3 text-left cursor-pointer hover:bg-elevated/30 transition-colors"
              onClick={() => setExpandedJob(isExpanded ? null : job.id)}
            >
              <div className="flex items-center justify-between mb-1.5">
                <span
                  className={`text-xs font-medium capitalize ${statusColors[job.status] ?? ''}`}
                >
                  {job.status}
                </span>
                <span className="text-[10px] text-on-bg-secondary font-mono">
                  {formatTimestamp(job.created_at)}
                </span>
              </div>
              <div className="flex items-center justify-between text-[10px] text-on-bg-secondary">
                <span className="font-mono">
                  {fileCount} file{fileCount !== 1 ? 's' : ''} / {formatSize(totalSize)}
                </span>
                <span className="text-on-bg-secondary/50">{isExpanded ? '▲' : '▼'}</span>
              </div>
              {job.error_message && (
                <div className="text-[10px] text-status-down mt-1 break-words">
                  {job.error_message}
                </div>
              )}
            </button>

            {/* Expanded file list */}
            {isExpanded && (
              <div className="mt-3 p-3 space-y-2">
                {job.files && job.files.length > 0 ? (
                  job.files.map((file) => (
                    <div key={file.id} className="flex items-center justify-between text-[10px]">
                      <div className="flex-1 min-w-0">
                        <div className="text-on-bg font-mono truncate">{file.file_name}</div>
                        <div className="text-on-bg-secondary">
                          {file.file_type} / {formatSize(file.size_bytes)}
                          {file.file_hash && (
                            <span className="ml-2 font-mono">
                              {file.file_hash.substring(0, 12)}
                            </span>
                          )}
                        </div>
                      </div>
                      <a
                        href={backupFileDownloadUrl(file.id)}
                        className="ml-2 shrink-0 rounded px-2 py-1 font-medium text-primary border border-primary/30 hover:bg-primary/10 transition-colors"
                        download
                      >
                        Download
                      </a>
                    </div>
                  ))
                ) : (
                  <div className="text-[10px] text-on-bg-secondary">No files</div>
                )}

                <div className="flex gap-1.5 pt-1">
                  {job.status === 'success' && (
                    <button
                      type="button"
                      onClick={onViewConfig}
                      className="rounded px-2 py-1 text-[10px] font-medium text-primary border border-primary/30 hover:bg-primary/10 transition-colors"
                    >
                      View Config
                    </button>
                  )}
                  <button
                    type="button"
                    disabled={deletingId !== null}
                    onClick={() => {
                      setDeleteError(null);
                      setDeleteTarget(job);
                    }}
                    className="rounded px-2 py-1 text-[10px] font-medium text-status-down border border-status-down/30 hover:bg-status-down/10 disabled:opacity-50 transition-colors"
                  >
                    {isDeletingThis ? 'Deleting...' : 'Delete'}
                  </button>
                </div>
              </div>
            )}
          </div>
        );
      })}

      <ConfirmDialog
        open={deleteTarget !== null}
        title="Delete device backup"
        message={
          deleteTarget
            ? `Delete this device backup from ${formatTimestamp(deleteTarget.created_at)}? This action cannot be undone.`
            : ''
        }
        confirmLabel={deletingId !== null ? 'Deleting...' : 'Delete backup'}
        busy={deletingId !== null}
        onConfirm={() => {
          void handleConfirmDelete();
        }}
        onCancel={() => {
          if (deletingId === null) {
            setDeleteTarget(null);
          }
        }}
      />
    </div>
  );
}
