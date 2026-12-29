/**
 * Exercises backup API boundary behavior so refactors preserve the documented contract.
 */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { setDocumentCookie } from '../test/documentCookie';
import { mockResponse } from '../test/mockResponse';
import {
  fetchBackupFileContent,
  fetchBackupJobs,
  fetchBulkOperationStatus,
  fetchLatestBackupJob,
  resetSSHHostKey,
  startBulkBackupRun,
  triggerBulkDownload,
} from './backup';
import {
  parseBackupFile,
  parseBackupJob,
  parseBulkBackupRun,
  parseBulkBackupRunItem,
} from './backupParsers';
import { ApiHttpError, ServerError, ValidationError } from './errors';

beforeEach(() => {
  vi.restoreAllMocks();
  setDocumentCookie('theia_csrf=backup-csrf');
});

describe('backup client', () => {
  it('fetches backup jobs and preserves empty-file defaults', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        mockResponse({
          data: [
            {
              id: 'job-1',
              device_id: 'dev-1',
              status: 'success',
              error_code: 'ssh_host_key_mismatch',
              created_at: '2026-01-01T00:00:00Z',
              files: [{ id: 'file-1', file_name: 'router.rsc' }],
            },
          ],
        }),
      ),
    );

    const jobs = await fetchBackupJobs('dev-1');

    expect(jobs).toHaveLength(1);
    expect(jobs[0].files[0]).toEqual({
      id: 'file-1',
      job_id: '',
      file_type: '',
      file_name: 'router.rsc',
      file_hash: '',
      size_bytes: 0,
      created_at: '',
    });
    expect(jobs[0].error_code).toBe('ssh_host_key_mismatch');
  });

  it('resets a device SSH host key with CSRF headers', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      mockResponse({
        data: {
          target: '10.8.20.1',
          port: 22,
          removed: true,
        },
      }),
    );
    vi.stubGlobal('fetch', fetchMock);

    await expect(resetSSHHostKey('dev-1')).resolves.toEqual({
      target: '10.8.20.1',
      port: 22,
      removed: true,
    });
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/devices/dev-1/ssh-host-key/reset', {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'backup-csrf',
      },
      body: undefined,
    });
  });

  it('parses bulk operation status metadata defaults', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        mockResponse({
          data: {
            bulk_backup_run: { can_pause: true, can_resume: true, can_cancel: true },
            bulk_download: { max_files: 250, distributed: true },
          },
        }),
      ),
    );

    await expect(fetchBulkOperationStatus()).resolves.toMatchObject({
      bulk_backup_run: { can_pause: true, can_resume: true, can_cancel: true },
      bulk_download: { max_files: 250, distributed: true },
    });
  });

  it('treats 409 bulk-run responses as the current run payload', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        mockResponse(
          {
            data: {
              id: 'run-1',
              status: 'running',
              batch_size: 25,
              total_count: 2,
              created_at: '2026-01-01T00:00:00Z',
              items: [],
            },
          },
          { ok: false, status: 409, statusText: 'Conflict' },
        ),
      ),
    );

    await expect(startBulkBackupRun(['dev-1', 'dev-2'])).resolves.toMatchObject({
      id: 'run-1',
      status: 'running',
      batch_size: 25,
      total_count: 2,
    });
  });

  it('defaults backup file content download URLs to the file download endpoint', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValue(
          mockResponse({ data: { content: 'export compact', inline: true, size_bytes: 14 } }),
        ),
    );

    await expect(fetchBackupFileContent('file-1')).resolves.toEqual({
      content: 'export compact',
      inline: true,
      download_url: '/api/v1/backup-files/file-1/download',
      size_bytes: 14,
      max_inline_size_bytes: 0,
    });
  });

  it('falls back to saveBlob and defers object URL revocation when showSaveFilePicker fails with SecurityError', async () => {
    vi.useFakeTimers();
    try {
      const mockSecurityError = new DOMException('User activation expired', 'SecurityError');
      (globalThis as unknown as { showSaveFilePicker: unknown }).showSaveFilePicker = vi
        .fn()
        .mockRejectedValue(mockSecurityError);

      const blob = new Blob(['zip-content'], { type: 'application/zip' });
      const response = new Response(blob, {
        status: 200,
        headers: { 'Content-Disposition': 'attachment; filename="backups.zip"' },
      });

      vi.stubGlobal('fetch', vi.fn().mockResolvedValue(response));
      const createObjectURL = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:mock-url');
      const revokeObjectURL = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});

      const result = await triggerBulkDownload(['dev-1']);
      expect(result).toBe('saved');
      expect(createObjectURL).toHaveBeenCalled();
      expect(revokeObjectURL).not.toHaveBeenCalled();

      vi.advanceTimersByTime(1000);
      expect(revokeObjectURL).toHaveBeenCalledWith('blob:mock-url');
    } finally {
      delete (globalThis as unknown as { showSaveFilePicker?: unknown }).showSaveFilePicker;
      vi.useRealTimers();
    }
  });

  it('falls back to saveBlob when showSaveFilePicker fails with NotAllowedError', async () => {
    vi.useFakeTimers();
    try {
      const mockNotAllowedError = new DOMException('Permission denied', 'NotAllowedError');
      (globalThis as unknown as { showSaveFilePicker: unknown }).showSaveFilePicker = vi
        .fn()
        .mockRejectedValue(mockNotAllowedError);

      const blob = new Blob(['zip-content'], { type: 'application/zip' });
      const response = new Response(blob, {
        status: 200,
        headers: {
          'Content-Disposition': "attachment; filename*=UTF-8''dir%2Fsub%5Cbackups.zip",
        },
      });

      vi.stubGlobal('fetch', vi.fn().mockResolvedValue(response));
      const createObjectURL = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:fallback-url');
      const revokeObjectURL = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});

      const result = await triggerBulkDownload(['dev-1']);
      expect(result).toBe('saved');
      expect(createObjectURL).toHaveBeenCalled();

      vi.advanceTimersByTime(1000);
      expect(revokeObjectURL).toHaveBeenCalledWith('blob:fallback-url');
    } finally {
      delete (globalThis as unknown as { showSaveFilePicker?: unknown }).showSaveFilePicker;
      vi.useRealTimers();
    }
  });

  it('returns cancelled when showSaveFilePicker throws AbortError', async () => {
    const mockAbortError = new DOMException('The user aborted a request.', 'AbortError');
    (globalThis as unknown as { showSaveFilePicker: unknown }).showSaveFilePicker = vi
      .fn()
      .mockRejectedValue(mockAbortError);

    const blob = new Blob(['zip-content'], { type: 'application/zip' });
    const response = new Response(blob, {
      status: 200,
      headers: { 'Content-Disposition': 'attachment; filename="backups.zip"' },
    });

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(response));

    const result = await triggerBulkDownload(['dev-1']);
    expect(result).toBe('cancelled');

    delete (globalThis as unknown as { showSaveFilePicker?: unknown }).showSaveFilePicker;
  });

  it('returns null from fetchLatestBackupJob only on 404 and rethrows auth, server, and network failures', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockResponse(
          { error: 'no backups found' },
          { ok: false, status: 404, statusText: 'Not Found' },
        ),
      )
      .mockResolvedValueOnce(
        mockResponse({ error: 'forbidden' }, { ok: false, status: 403, statusText: 'Forbidden' }),
      )
      .mockResolvedValueOnce(
        mockResponse(
          { error: 'db crash ref: bkp-500' },
          { ok: false, status: 500, statusText: 'Internal Server Error' },
        ),
      )
      .mockRejectedValueOnce(new TypeError('network offline'));
    vi.stubGlobal('fetch', fetchMock);

    await expect(fetchLatestBackupJob('dev-1')).resolves.toBeNull();
    await expect(fetchLatestBackupJob('dev-1')).rejects.toBeInstanceOf(ApiHttpError);
    await expect(fetchLatestBackupJob('dev-1')).rejects.toEqual(
      new ServerError('Something went wrong (ref: bkp-500)', 'bkp-500'),
    );
    await expect(fetchLatestBackupJob('dev-1')).rejects.toThrow('network offline');
  });

  it('maps triggerBulkDownload 400/409 to ValidationError and 5xx to ServerError while forwarding signal', async () => {
    const controller = new AbortController();
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockResponse({ error: 'no devices selected' }, { ok: false, status: 400 }),
      )
      .mockResolvedValueOnce(
        mockResponse({ error: 'download conflict' }, { ok: false, status: 409 }),
      )
      .mockResolvedValueOnce(
        mockResponse({ error: 'zip crash ref: zip-9' }, { ok: false, status: 502 }),
      );
    vi.stubGlobal('fetch', fetchMock);

    await expect(triggerBulkDownload([], { signal: controller.signal })).rejects.toEqual(
      new ValidationError('no devices selected'),
    );
    await expect(triggerBulkDownload(['dev-1'])).rejects.toEqual(
      new ValidationError('download conflict'),
    );
    await expect(triggerBulkDownload(['dev-1'])).rejects.toEqual(
      new ServerError('Something went wrong (ref: zip-9)', 'zip-9'),
    );
    expect(fetchMock).toHaveBeenNthCalledWith(
      1,
      '/api/v1/backups/bulk-download',
      expect.objectContaining({ signal: controller.signal }),
    );
  });

  it('guards backup parsers against missing envelopes and non-finite numbers', () => {
    expect(parseBackupFile(null)).toEqual({
      id: '',
      job_id: '',
      file_type: '',
      file_name: '',
      file_hash: '',
      size_bytes: 0,
      created_at: '',
    });
    expect(parseBackupJob(undefined)).toEqual({
      id: '',
      device_id: '',
      status: 'pending',
      error_message: '',
      error_code: undefined,
      created_at: '',
      files: [],
    });
    expect(
      parseBulkBackupRunItem({ file_count: Number.NaN, byte_count: Number.POSITIVE_INFINITY }),
    ).toMatchObject({
      status: 'checking',
      file_count: 0,
      byte_count: 0,
    });
    expect(parseBulkBackupRun({ total_count: Number.NaN, items: [null] })).toMatchObject({
      status: 'running',
      total_count: 0,
      items: [expect.objectContaining({ status: 'checking', file_count: 0 })],
    });
  });
});
