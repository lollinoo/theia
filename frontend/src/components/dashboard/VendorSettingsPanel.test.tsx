/**
 * Exercises vendor settings panel behavior for async races, error rendering, decimal scale drafts, and label accessibility.
 */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fetchVendorConfig, updateVendorConfig } from '../../api/client';
import type { VendorConfig } from '../../types/api';
import { VendorSettingsPanel } from './VendorSettingsPanel';

vi.mock('../../api/client', () => ({
  fetchVendorConfig: vi.fn(),
  updateVendorConfig: vi.fn(),
}));

function mockVendorConfig(overrides: Partial<VendorConfig> = {}): VendorConfig {
  return {
    name: 'mikrotik',
    display_name: 'MikroTik',
    config: {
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
        commands: [],
      },
    },
    ...overrides,
  };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

beforeEach(() => {
  vi.resetAllMocks();
});

describe('VendorSettingsPanel', () => {
  it('renders load errors in an alert instead of Vendor not found (F-05)', async () => {
    vi.mocked(fetchVendorConfig).mockRejectedValueOnce(new Error('backend unavailable'));

    render(<VendorSettingsPanel vendorName="mikrotik" />);

    expect(await screen.findByRole('alert')).toHaveTextContent('backend unavailable');
    expect(screen.queryByText('Vendor not found')).not.toBeInTheDocument();
  });

  it('ignores stale vendor config responses when vendorName changes mid-flight (F-05)', async () => {
    const mikrotikReq = deferred<VendorConfig>();
    const ciscoReq = deferred<VendorConfig>();
    vi.mocked(fetchVendorConfig).mockImplementation((vendor) =>
      vendor === 'mikrotik' ? mikrotikReq.promise : ciscoReq.promise,
    );

    const { rerender } = render(<VendorSettingsPanel vendorName="mikrotik" />);
    rerender(<VendorSettingsPanel vendorName="cisco" />);

    await act(async () => {
      ciscoReq.resolve(mockVendorConfig({ name: 'cisco', display_name: 'Cisco IOS' }));
      await ciscoReq.promise;
    });
    expect(screen.getByText('Cisco IOS Settings')).toBeInTheDocument();

    await act(async () => {
      mikrotikReq.resolve(mockVendorConfig({ name: 'mikrotik', display_name: 'MikroTik' }));
      await mikrotikReq.promise;
    });
    expect(screen.getByText('Cisco IOS Settings')).toBeInTheDocument();
    expect(screen.queryByText('MikroTik Settings')).not.toBeInTheDocument();
  });

  it('supports decimal typing as a string draft for Temperature Scale, validates on blur/save, and associates all labels (F-29, F-33)', async () => {
    const initial = mockVendorConfig();
    vi.mocked(fetchVendorConfig).mockResolvedValueOnce(initial);
    vi.mocked(updateVendorConfig).mockResolvedValueOnce({
      ...initial,
      config: {
        ...initial.config,
        snmp: { ...initial.config.snmp, temperature_scale: 0.25 },
      },
    });

    render(<VendorSettingsPanel vendorName="mikrotik" />);

    const scaleInput = (await screen.findByLabelText('Temperature Scale')) as HTMLInputElement;
    expect(screen.getByLabelText('CPU')).toHaveValue('cpu_query');
    expect(screen.getByLabelText('Memory')).toHaveValue('mem_query');
    expect(screen.getByLabelText('Temperature')).toHaveValue('temp_query');
    expect(screen.getByLabelText('Uptime')).toHaveValue('uptime_query');
    expect(screen.getByLabelText('Temperature OID')).toHaveValue('1.3.6.1.4.1.14988.1.1.3.10.0');
    expect(screen.getByLabelText('CPU OID')).toBeInTheDocument();
    expect(screen.getByLabelText('Memory Used OID')).toBeInTheDocument();
    expect(screen.getByLabelText('Memory Total OID')).toBeInTheDocument();

    // Clearing and typing partial decimal "0." must NOT snap back to "0"
    fireEvent.change(scaleInput, { target: { value: '' } });
    expect(scaleInput.value).toBe('');
    fireEvent.blur(scaleInput);
    expect(screen.getByRole('alert')).toHaveTextContent('Temperature scale is required');

    // Save blocked while invalid
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));
    expect(updateVendorConfig).not.toHaveBeenCalled();

    fireEvent.change(scaleInput, { target: { value: '0.' } });
    expect(scaleInput.value).toBe('0.');

    fireEvent.change(scaleInput, { target: { value: '0.25' } });
    expect(scaleInput.value).toBe('0.25');

    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));
    await waitFor(() => {
      expect(updateVendorConfig).toHaveBeenCalledWith(
        'mikrotik',
        expect.objectContaining({
          snmp: expect.objectContaining({ temperature_scale: 0.25 }),
        }),
      );
    });
    expect(await screen.findByRole('button', { name: 'Saved!' })).toBeInTheDocument();
  });
});
