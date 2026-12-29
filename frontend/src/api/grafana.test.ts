/**
 * Exercises Grafana API boundary behavior so refactors preserve the documented contract.
 */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { setDocumentCookie } from '../test/documentCookie';
import { mockResponse } from '../test/mockResponse';
import {
  checkPrometheusHealth,
  createGrafanaDashboardProfile,
  fetchGrafanaDashboardConfig,
  saveDeviceGrafanaDashboardOverride,
} from './grafana';

function templateVariable(name: string): string {
  return ['$', '{', name, '}'].join('');
}

function grafanaConfigPayload() {
  const deviceIdUrlTemplate = `https://grafana/d/${templateVariable('device_id')}`;

  return {
    data: {
      profiles: [
        {
          id: 'profile-1',
          name: 'Grafana',
          url_template: deviceIdUrlTemplate,
          variable_source: 'device',
          is_default: true,
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-01T00:00:00Z',
        },
      ],
      default_profile_id: 'profile-1',
      device_overrides: {},
    },
  };
}

beforeEach(() => {
  vi.restoreAllMocks();
  setDocumentCookie('theia_csrf=grafana-csrf');
});

describe('grafana client', () => {
  it('fetches and parses dashboard config', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(mockResponse(grafanaConfigPayload())));

    const config = await fetchGrafanaDashboardConfig();

    expect(config.profiles).toHaveLength(1);
    expect(config.profiles[0]).toMatchObject({ id: 'profile-1', variable_source: 'hostname' });
    expect(config.default_profile_id).toBe('profile-1');
  });

  it('posts dashboard profile changes with CSRF', async () => {
    const fetchMock = vi.fn().mockResolvedValue(mockResponse(grafanaConfigPayload()));
    vi.stubGlobal('fetch', fetchMock);

    await createGrafanaDashboardProfile({
      name: 'Grafana',
      url_template: `https://grafana/d/${templateVariable('device_id')}`,
      variable_source: 'device',
      is_default: true,
    });

    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/grafana/dashboard-profiles',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({ 'X-CSRF-Token': 'grafana-csrf' }),
      }),
    );
  });

  it('saves device dashboard overrides through the device override endpoint', async () => {
    const fetchMock = vi.fn().mockResolvedValue(mockResponse(grafanaConfigPayload()));
    vi.stubGlobal('fetch', fetchMock);

    await saveDeviceGrafanaDashboardOverride('device/1', {
      profile_id: 'profile-1',
      custom_url: '',
    });

    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/grafana/device-overrides/device%2F1');
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({
      profile_id: 'profile-1',
      custom_url: '',
    });
  });

  it('normalizes Prometheus health failures to unavailable results and masks 5xx details', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockResponse({ error: 'offline' }, { ok: false, status: 503, statusText: 'Unavailable' }),
      )
      .mockResolvedValueOnce(
        mockResponse({ error: 'forbidden' }, { ok: false, status: 403, statusText: 'Forbidden' }),
      );
    vi.stubGlobal('fetch', fetchMock);

    await expect(checkPrometheusHealth()).resolves.toEqual({
      available: false,
      url: '',
      error: 'Something went wrong',
    });
    await expect(checkPrometheusHealth()).resolves.toEqual({
      available: false,
      url: '',
      error: '/api/v1/prometheus/health failed: 403 forbidden',
    });
  });

  it('rethrows abort errors from checkPrometheusHealth when caller signal is aborted', async () => {
    const controller = new AbortController();
    const abortError = new DOMException('Aborted', 'AbortError');
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(abortError));
    controller.abort(abortError);

    await expect(checkPrometheusHealth(controller.signal)).rejects.toBe(abortError);
  });
});
