/**
 * Exercises vendor API boundary behavior so refactors preserve the documented contract.
 */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { setDocumentCookie } from '../test/documentCookie';
import { mockResponse } from '../test/mockResponse';
import { type VendorConfig } from '../types/api';
import { fetchVendorConfig, updateVendorConfig } from './vendor';

function vendorConfig(name: string): VendorConfig {
  return {
    name,
    display_name: 'MikroTik',
    config: {
      vendor: { name, display_name: 'MikroTik' },
      detection: {
        sys_object_id_prefixes: ['1.3.6.1.4.1.14988'],
        sys_descr_patterns: ['RouterOS'],
      },
      metrics: {
        prometheus: {
          cpu: 'cpu_query',
          memory: 'mem_query',
          temperature: 'temp_query',
          uptime: 'uptime_query',
        },
      },
      snmp: {
        temperature_oid: '1.3.6.1.4.1.14988.1.1.3.10.0',
        temperature_scale: 0.1,
        cpu_oid: '1.3.6.1.2.1.25.3.3.1.2',
        memory_used_oid: '1.3.6.1.2.1.25.2.3.1.6',
        memory_total_oid: '1.3.6.1.2.1.25.2.3.1.5',
      },
      backup: {
        supported: true,
        methods: ['ssh'],
        default_method: 'ssh',
        ssh_commands: {
          export_running: '/export',
          export_compact: '/export compact',
          export_verbose: '/export verbose',
          export_startup: '',
        },
      },
    },
  };
}

beforeEach(() => {
  vi.restoreAllMocks();
  setDocumentCookie('theia_csrf=vendor-csrf');
});

describe('vendor client', () => {
  it('fetches individual vendor configs through encoded names and forwards signal', async () => {
    const controller = new AbortController();
    const fetchMock = vi
      .fn()
      .mockResolvedValue(mockResponse({ data: vendorConfig('acme/vendor') }));
    vi.stubGlobal('fetch', fetchMock);

    await expect(fetchVendorConfig('acme/vendor', controller.signal)).resolves.toEqual(
      vendorConfig('acme/vendor'),
    );
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/vendors/acme%2Fvendor');
    expect(fetchMock.mock.calls[0][1]).toEqual(
      expect.objectContaining({ signal: controller.signal }),
    );
  });

  it('normalizes missing nested config sections and non-finite scale safely', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        mockResponse({
          data: {
            name: 'mikrotik',
            display_name: 'MikroTik',
            config: { snmp: { temperature_scale: Number.NaN } },
          },
        }),
      ),
    );

    const parsed = await fetchVendorConfig('mikrotik');
    expect(parsed.config.metrics.prometheus).toEqual({
      cpu: '',
      memory: '',
      temperature: '',
      uptime: '',
    });
    expect(parsed.config.snmp.temperature_scale).toBe(0);
    expect(parsed.config.backup.supported).toBe(false);
  });

  it('updates vendor configs with raw config payload and CSRF', async () => {
    const cfg = vendorConfig('mikrotik');
    const fetchMock = vi.fn().mockResolvedValue(mockResponse({ data: cfg }));
    vi.stubGlobal('fetch', fetchMock);

    await updateVendorConfig('mikrotik', cfg.config);

    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/vendors/mikrotik',
      expect.objectContaining({
        method: 'PUT',
        headers: expect.objectContaining({ 'X-CSRF-Token': 'vendor-csrf' }),
        body: JSON.stringify(cfg.config),
      }),
    );
  });
});
