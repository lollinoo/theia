/**
 * Exercises settings API helpers and in-flight request deduplication.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setDocumentCookie } from '../test/documentCookie';
import { mockResponse } from '../test/mockResponse';
import { ApiHttpError, ServerError } from './errors';
import {
  fetchHealthRuntime,
  fetchSettings,
  fetchSettingsWithMetadata,
  fetchUserSettings,
  generateBridgeSecret,
  resetSettingsRequestCacheForTests,
  revokeBridgeSecret,
  rotateBridgeSecret,
  updateSetting,
  updateUserSettings,
} from './settings';

function sampleSettingsPayload() {
  return {
    data: {
      site_name: 'Theia Production',
      retention_days: '30',
    },
    secrets: {
      api_token: {
        present: true,
        redacted: true,
      },
    },
  };
}

beforeEach(() => {
  vi.restoreAllMocks();
  setDocumentCookie('theia_csrf=settings-csrf');
  resetSettingsRequestCacheForTests();
});

afterEach(() => {
  resetSettingsRequestCacheForTests();
});

describe('settings client', () => {
  it('deduplicates concurrent fetchSettingsWithMetadata requests', async () => {
    let resolveFetch!: (res: Response) => void;
    const pendingFetch = new Promise<Response>((resolve) => {
      resolveFetch = resolve;
    });

    const fetchMock = vi.fn().mockImplementation(() => pendingFetch);
    vi.stubGlobal('fetch', fetchMock);

    const call1 = fetchSettingsWithMetadata();
    const call2 = fetchSettingsWithMetadata();
    const call3 = fetchSettings();

    expect(fetchMock).toHaveBeenCalledTimes(1);

    resolveFetch(mockResponse(sampleSettingsPayload()));

    const [res1, res2, res3] = await Promise.all([call1, call2, call3]);
    expect(res1.data.site_name).toBe('Theia Production');
    expect(res2).toBe(res1);
    expect(res3.site_name).toBe('Theia Production');
  });

  it('issues a fresh request after the previous in-flight request finishes', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse(sampleSettingsPayload()))
      .mockResolvedValueOnce(
        mockResponse({
          data: { site_name: 'Updated Site' },
          secrets: {},
        }),
      );
    vi.stubGlobal('fetch', fetchMock);

    const first = await fetchSettingsWithMetadata();
    expect(first.data.site_name).toBe('Theia Production');
    expect(fetchMock).toHaveBeenCalledTimes(1);

    const second = await fetchSettingsWithMetadata();
    expect(second.data.site_name).toBe('Updated Site');
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it('resets in-flight request on error so retries can proceed', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockResponse({ error: 'service unavailable' }, { ok: false, status: 503 }),
      )
      .mockResolvedValueOnce(mockResponse(sampleSettingsPayload()));
    vi.stubGlobal('fetch', fetchMock);

    await expect(fetchSettingsWithMetadata()).rejects.toBeInstanceOf(ServerError);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    const recovered = await fetchSettingsWithMetadata();
    expect(recovered.data.site_name).toBe('Theia Production');
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it('clears in-flight cache on resetSettingsRequestCacheForTests', async () => {
    let resolveFirst!: (res: Response) => void;
    const firstPromise = new Promise<Response>((resolve) => {
      resolveFirst = resolve;
    });
    const fetchMock = vi
      .fn()
      .mockImplementationOnce(() => firstPromise)
      .mockResolvedValueOnce(mockResponse(sampleSettingsPayload()));
    vi.stubGlobal('fetch', fetchMock);

    void fetchSettingsWithMetadata();
    expect(fetchMock).toHaveBeenCalledTimes(1);

    resetSettingsRequestCacheForTests();

    void fetchSettingsWithMetadata();
    expect(fetchMock).toHaveBeenCalledTimes(2);

    resolveFirst(mockResponse(sampleSettingsPayload()));
  });

  it('clears in-flight cache when updateSetting is called', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse(null, { status: 200 }))
      .mockResolvedValueOnce(mockResponse(sampleSettingsPayload()));
    vi.stubGlobal('fetch', fetchMock);

    await updateSetting('site_name', 'New Name');
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/settings/site_name',
      expect.objectContaining({
        method: 'PUT',
        body: JSON.stringify({ value: 'New Name' }),
      }),
    );

    const fresh = await fetchSettingsWithMetadata();
    expect(fresh.data.site_name).toBe('Theia Production');
  });

  it('rejects fetchHealthRuntime on server or network errors instead of fabricating development', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse({ environment: 'production' }))
      .mockResolvedValueOnce(
        mockResponse(
          { error: 'health probe failed ref: h-500' },
          { ok: false, status: 500, statusText: 'Internal Server Error' },
        ),
      )
      .mockResolvedValueOnce(
        mockResponse(
          { error: 'unauthorized' },
          { ok: false, status: 401, statusText: 'Unauthorized' },
        ),
      )
      .mockRejectedValueOnce(new TypeError('network down'));
    vi.stubGlobal('fetch', fetchMock);

    await expect(fetchHealthRuntime()).resolves.toEqual({ environment: 'production' });
    await expect(fetchHealthRuntime()).rejects.toEqual(
      new ServerError('Something went wrong (ref: h-500)', 'h-500'),
    );
    await expect(fetchHealthRuntime()).rejects.toBeInstanceOf(ApiHttpError);
    await expect(fetchHealthRuntime()).rejects.toThrow('network down');
  });

  it('validates user settings and bridge secret responses without crashing on malformed payloads', async () => {
    const controller = new AbortController();
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockResponse({
          user: { id: 'u-1', username: 'alice' },
          preferences: {
            bridge_port: '1337@evil.com#',
            global_bridge_port: 2444,
            bridge_port_override: 999999,
          },
          bridge: { configured: true, credential: { id: 'cred-1', status: 'active' } },
        }),
      )
      .mockResolvedValueOnce(mockResponse(null))
      .mockResolvedValueOnce(mockResponse({ secret: 'sec-1', shown_once: true }))
      .mockResolvedValueOnce(mockResponse({ secret: 'sec-2', shown_once: true }))
      .mockResolvedValueOnce(mockResponse({ id: 'cred-1', status: 'revoked' }));
    vi.stubGlobal('fetch', fetchMock);

    await expect(fetchUserSettings(controller.signal)).resolves.toEqual({
      user: { id: 'u-1', username: 'alice', email: '', display_name: '' },
      preferences: {
        timezone: '',
        locale: '',
        bridge_port: 2444,
        global_bridge_port: 2444,
        bridge_port_override: null,
      },
      bridge: {
        configured: true,
        credential: { id: 'cred-1', secret_prefix: '', status: 'active', created_at: '' },
      },
    });
    expect(fetchMock).toHaveBeenNthCalledWith(
      1,
      '/api/v1/settings/me',
      expect.objectContaining({ signal: controller.signal }),
    );

    await expect(updateUserSettings({ timezone: 'UTC' })).resolves.toEqual({
      user: { id: '', username: '', email: '', display_name: '' },
      preferences: {
        timezone: '',
        locale: '',
        bridge_port: 1337,
        global_bridge_port: 1337,
        bridge_port_override: null,
      },
      bridge: { configured: false },
    });
    await expect(generateBridgeSecret()).resolves.toMatchObject({
      secret: 'sec-1',
      shown_once: true,
      credential: { id: '', status: '' },
    });
    await expect(rotateBridgeSecret('rotate')).resolves.toMatchObject({
      secret: 'sec-2',
      shown_once: true,
    });
    await expect(revokeBridgeSecret('revoke')).resolves.toEqual({
      id: 'cred-1',
      secret_prefix: '',
      status: 'revoked',
      created_at: '',
    });
  });
});
