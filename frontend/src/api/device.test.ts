/**
 * Exercises device API boundary behavior so refactors preserve the documented contract.
 */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { deviceResource } from '../test/deviceFixtures';
import { setDocumentCookie } from '../test/documentCookie';
import { mockResponse } from '../test/mockResponse';
import {
  type CreateDevicePayload,
  checkDeviceAddressReachability,
  createBridgeLaunchRequest,
  createDevice,
  createLink,
  fetchDeviceInterfaces,
  fetchDevices,
  fetchLinks,
  fetchOrphanDevices,
  testSNMPConnection,
  testSSHConnection,
} from './device';
import { ApiHttpError, ServerError, ValidationError } from './errors';

beforeEach(() => {
  vi.restoreAllMocks();
  setDocumentCookie('theia_csrf=device-csrf');
});

describe('device client', () => {
  it('fetches and parses devices from the device resource module', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValue(mockResponse({ data: [deviceResource('dev-1', 'r1', '10.0.0.1')] })),
    );

    const devices = await fetchDevices();

    expect(devices).toHaveLength(1);
    expect(devices[0]).toMatchObject({
      id: 'dev-1',
      hostname: 'r1',
      ip: '10.0.0.1',
      status: 'up',
    });
  });

  it('keeps createDevice validation error behavior', async () => {
    const payload: CreateDevicePayload = {
      hostname: 'r1',
      ip: '10.0.0.1',
      snmp: { version: '2c', community: 'public' },
    };
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValue(
          mockResponse(
            { error: 'a device with IP/host "10.0.0.1" already exists' },
            { ok: false, status: 409, statusText: 'Conflict' },
          ),
        ),
    );

    await expect(createDevice(payload)).rejects.toThrow(ValidationError);
    await expect(createDevice(payload)).rejects.toThrow(
      'a device with IP/host "10.0.0.1" already exists',
    );
  });

  it('fetches and parses topology links', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        mockResponse({
          data: [
            {
              id: 'link-1',
              source_device_id: 'dev-a',
              source_if_name: 'ether1',
              target_device_id: 'dev-b',
              target_if_name: 'ether2',
              discovery_protocol: 'lldp',
            },
          ],
        }),
      ),
    );

    const links = await fetchLinks();

    expect(links).toHaveLength(1);
    expect(links[0]).toMatchObject({
      id: 'link-1',
      source_if_name: 'ether1',
      discovery_protocol: 'lldp',
    });
  });

  it('requests bridge launch tokens without a body', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      mockResponse({
        launch_token: 'launch-token',
        expires_at: '2026-05-04T19:15:00Z',
      }),
    );
    vi.stubGlobal('fetch', fetchMock);

    const result = await createBridgeLaunchRequest('device-1');

    expect(result.launch_token).toBe('launch-token');
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/bridge/launch-requests/device-1',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({ 'X-CSRF-Token': 'device-csrf' }),
      }),
    );
    expect(fetchMock.mock.calls[0][1]?.body).toBeUndefined();
  });

  it('parses SNMP test defaults and optional fields', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        mockResponse({
          success: true,
          sys_name: 'router-1',
          sys_descr: 'RouterOS',
          target_ip: '10.0.0.1',
          snmp_version: '2c',
        }),
      ),
    );

    await expect(testSNMPConnection('device-1')).resolves.toEqual({
      success: true,
      sys_name: 'router-1',
      sys_descr: 'RouterOS',
      target_ip: '10.0.0.1',
      snmp_version: '2c',
      error: undefined,
    });
  });

  it('parses SSH test host-key mismatch error codes', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        mockResponse({
          success: false,
          error: 'SSH connection to 10.8.20.1 failed: SSH host key mismatch for 10.8.20.1:22',
          error_code: 'ssh_host_key_mismatch',
        }),
      ),
    );

    await expect(testSSHConnection('device-1')).resolves.toEqual({
      success: false,
      error: 'SSH connection to 10.8.20.1 failed: SSH host key mismatch for 10.8.20.1:22',
      error_code: 'ssh_host_key_mismatch',
    });
  });

  it('preserves typed ServerError and ApiHttpError without re-wrapping on device and link reads', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockResponse({ error: 'db crash ref: dev-1' }, { ok: false, status: 500 }),
      )
      .mockResolvedValueOnce(mockResponse({ error: 'forbidden' }, { ok: false, status: 403 }))
      .mockResolvedValueOnce(mockResponse({ error: 'bad gateway' }, { ok: false, status: 502 }))
      .mockResolvedValueOnce(mockResponse({ error: 'not found' }, { ok: false, status: 404 }));
    vi.stubGlobal('fetch', fetchMock);

    await expect(fetchDevices()).rejects.toEqual(
      new ServerError('Something went wrong (ref: dev-1)', 'dev-1'),
    );
    await expect(fetchOrphanDevices()).rejects.toBeInstanceOf(ApiHttpError);
    await expect(fetchLinks()).rejects.toBeInstanceOf(ServerError);
    await expect(fetchDeviceInterfaces('dev-1')).rejects.toMatchObject({
      name: 'ApiHttpError',
      status: 404,
    });
  });

  it('guards null responses and non-finite link speeds without throwing TypeError', async () => {
    const controller = new AbortController();
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse(null))
      .mockResolvedValueOnce(mockResponse(null))
      .mockResolvedValueOnce(mockResponse(null))
      .mockResolvedValueOnce(mockResponse(null))
      .mockResolvedValueOnce(
        mockResponse({
          data: {
            id: 'link-1',
            source_device_id: 'dev-1',
            source_if_name: 'eth0',
            target_device_id: 'dev-2',
            target_if_name: 'eth1',
            source_if_speed: Number.NaN,
            target_if_speed: Number.POSITIVE_INFINITY,
          },
        }),
      );
    vi.stubGlobal('fetch', fetchMock);

    await expect(checkDeviceAddressReachability('dev-1', controller.signal)).resolves.toEqual([]);
    await expect(testSNMPConnection('dev-1')).resolves.toMatchObject({ success: false });
    await expect(testSSHConnection('dev-1')).resolves.toMatchObject({ success: false });
    await expect(createBridgeLaunchRequest('dev-1')).rejects.toThrow(
      'invalid bridge launch response',
    );
    await expect(
      createLink({
        source_device_id: 'dev-1',
        source_if_name: 'eth0',
        target_device_id: 'dev-2',
        target_if_name: 'eth1',
      }),
    ).resolves.toMatchObject({
      source_if_speed: 0,
      target_if_speed: 0,
    });
    expect(fetchMock).toHaveBeenNthCalledWith(
      1,
      '/api/v1/devices/dev-1/addresses/reachability',
      expect.objectContaining({ signal: controller.signal }),
    );
  });
});
