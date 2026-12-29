/**
 * Exercises backup history polling lifecycle behavior.
 */
import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { deleteBackupJob, fetchBackupJobs } from '../../api/client';
import type { BackupJob } from '../../types/api';
import { BackupHistoryTable } from './BackupHistoryTable';

vi.mock('../../api/client', () => ({
  backupFileDownloadUrl: vi.fn((id: string) => `/backups/${id}`),
  deleteBackupJob: vi.fn(),
  fetchBackupJobs: vi.fn(),
}));

function mockBackupJob(overrides: Partial<BackupJob> = {}): BackupJob {
  return {
    id: 'job-1',
    device_id: 'dev-1',
    status: 'running',
    error_message: '',
    created_at: '2026-06-28T00:00:00Z',
    files: [],
    ...overrides,
  };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((resolvePromise) => {
    resolve = resolvePromise;
  });
  return { promise, resolve };
}

async function flushPromises() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
  });
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.resetAllMocks();
  vi.mocked(deleteBackupJob).mockResolvedValue(undefined);
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  vi.clearAllTimers();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('BackupHistoryTable polling', () => {
  it('does not overlap a slow request and stops after the active job completes', async () => {
    const firstPoll = deferred<BackupJob[]>();
    vi.mocked(fetchBackupJobs)
      .mockResolvedValueOnce([mockBackupJob()])
      .mockImplementationOnce(() => firstPoll.promise)
      .mockResolvedValue([mockBackupJob({ status: 'success' })]);

    render(<BackupHistoryTable deviceId="dev-1" onViewConfig={vi.fn()} />);
    await flushPromises();
    expect(screen.getByText('running')).toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });
    expect(fetchBackupJobs).toHaveBeenCalledTimes(2);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000);
    });
    expect(fetchBackupJobs).toHaveBeenCalledTimes(2);

    await act(async () => {
      firstPoll.resolve([mockBackupJob({ status: 'success' })]);
      await firstPoll.promise;
    });
    expect(screen.getByText('success')).toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000);
    });
    expect(fetchBackupJobs).toHaveBeenCalledTimes(2);
  });

  it('retries after a failed poll while an active job remains visible', async () => {
    vi.mocked(fetchBackupJobs)
      .mockResolvedValueOnce([mockBackupJob()])
      .mockRejectedValueOnce(new Error('temporary'))
      .mockResolvedValueOnce([mockBackupJob({ status: 'success' })]);

    render(<BackupHistoryTable deviceId="dev-1" onViewConfig={vi.fn()} />);
    await flushPromises();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });
    expect(fetchBackupJobs).toHaveBeenCalledTimes(2);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });
    expect(fetchBackupJobs).toHaveBeenCalledTimes(3);
    expect(screen.getByText('success')).toBeInTheDocument();
  });

  it('does not let an old device poll overwrite a newer device load', async () => {
    const oldDevicePoll = deferred<BackupJob[]>();
    vi.mocked(fetchBackupJobs).mockImplementation((deviceId: string) => {
      if (deviceId === 'dev-2') {
        return Promise.resolve([
          mockBackupJob({ id: 'job-new', device_id: 'dev-2', status: 'success' }),
        ]);
      }
      if (vi.mocked(fetchBackupJobs).mock.calls.length === 1) {
        return Promise.resolve([mockBackupJob({ id: 'job-old', status: 'running' })]);
      }
      return oldDevicePoll.promise;
    });

    const view = render(<BackupHistoryTable deviceId="dev-1" onViewConfig={vi.fn()} />);
    await flushPromises();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });

    view.rerender(<BackupHistoryTable deviceId="dev-2" onViewConfig={vi.fn()} />);
    await flushPromises();
    expect(screen.getByText('success')).toBeInTheDocument();

    await act(async () => {
      oldDevicePoll.resolve([mockBackupJob({ id: 'job-old', status: 'failed' })]);
      await oldDevicePoll.promise;
    });

    expect(screen.getByText('success')).toBeInTheDocument();
    expect(screen.queryByText('failed')).not.toBeInTheDocument();
  });

  it('resets previous device jobs on deviceId change and surfaces load errors inline (F-05, F-34)', async () => {
    const dev2Deferred = deferred<BackupJob[]>();
    vi.mocked(fetchBackupJobs)
      .mockResolvedValueOnce([
        mockBackupJob({ id: 'job-1', device_id: 'dev-1', status: 'success', created_at: 'bad-ts' }),
      ])
      .mockReturnValueOnce(dev2Deferred.promise)
      .mockRejectedValueOnce(new Error('history load failed'));

    const view = render(<BackupHistoryTable deviceId="dev-1" onViewConfig={vi.fn()} />);
    await flushPromises();
    expect(screen.getByText('success')).toBeInTheDocument();
    expect(screen.getByText('bad-ts')).toBeInTheDocument();
    expect(screen.queryByText('Invalid Date')).not.toBeInTheDocument();

    // Switching to dev-2 immediately clears dev-1 jobs and shows Loading...
    view.rerender(<BackupHistoryTable deviceId="dev-2" onViewConfig={vi.fn()} />);
    expect(screen.getByText('Loading...')).toBeInTheDocument();
    expect(screen.queryByText('success')).not.toBeInTheDocument();

    // Switching to dev-3 which rejects displays an inline alert instead of "No backups found"
    view.rerender(<BackupHistoryTable deviceId="dev-3" onViewConfig={vi.fn()} />);
    await flushPromises();
    expect(screen.getByRole('alert')).toHaveTextContent('history load failed');
    expect(screen.queryByText('No backups found')).not.toBeInTheDocument();
  });

  it('requires confirmation before deleting a backup and surfaces delete errors cleanly (F-12)', async () => {
    vi.mocked(fetchBackupJobs).mockResolvedValueOnce([
      mockBackupJob({ id: 'job-del', status: 'success' }),
    ]);
    vi.mocked(deleteBackupJob).mockRejectedValueOnce(new Error('delete forbidden'));

    render(<BackupHistoryTable deviceId="dev-1" onViewConfig={vi.fn()} />);
    await flushPromises();

    // Expand job row
    fireEvent.click(screen.getByRole('button', { name: /success/i }));
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));

    // ConfirmDialog opens; API is not called yet
    expect(screen.getByRole('dialog', { name: 'Delete device backup' })).toBeInTheDocument();
    expect(deleteBackupJob).not.toHaveBeenCalled();

    // Confirm deletion -> rejection surfaces inline alert without unhandled rejection
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Delete backup' }));
      await Promise.resolve();
    });
    expect(deleteBackupJob).toHaveBeenCalledWith('job-del');
    expect(screen.getByRole('alert')).toHaveTextContent('delete forbidden');

    // Retry and succeed
    vi.mocked(deleteBackupJob).mockResolvedValueOnce(undefined);
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Delete backup' }));
      await Promise.resolve();
    });
    expect(screen.getByText('No backups found')).toBeInTheDocument();
  });
});
