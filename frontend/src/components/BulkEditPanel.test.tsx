/**
 * Exercises bulk edit panel component behavior so refactors preserve the documented contract.
 */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  checkPrometheusHealth,
  deleteDevice,
  fetchAreas,
  removeDeviceFromCanvasMap,
  updateCanvasMapDeviceAreas,
  updateDevice,
} from '../api/client';
import { ServerError, ValidationError } from '../api/errors';
import type { Device } from '../types/api';
import { BulkEditPanel } from './BulkEditPanel';

// Mock API calls
vi.mock('../api/client', () => ({
  checkPrometheusHealth: vi.fn().mockImplementation(() => new Promise<never>(() => {})),
  fetchAreas: vi.fn().mockImplementation(() => new Promise<never>(() => {})),
  fetchCredentialProfiles: vi.fn().mockImplementation(() => new Promise<never>(() => {})),
  updateDevice: vi.fn().mockResolvedValue({}),
  updateCanvasMapDeviceAreas: vi.fn().mockResolvedValue({}),
  deleteDevice: vi.fn().mockResolvedValue(undefined),
  removeDeviceFromCanvasMap: vi.fn().mockResolvedValue(undefined),
}));

function mockDevice(overrides: Partial<Device> = {}): Device {
  return {
    id: 'dev-1',
    hostname: 'router-01',
    ip: '10.0.0.1',
    device_type: 'router',
    status: 'up',
    sys_name: 'router-01',
    sys_descr: 'RouterOS',
    hardware_model: 'RB4011',
    vendor: 'mikrotik',
    managed: true,
    interfaces: [],
    backup_supported: true,
    metrics_source: 'snmp',
    prometheus_label_name: 'instance',
    prometheus_label_value: '10.0.0.1:9100',
    area_ids: [],
    ...overrides,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(checkPrometheusHealth).mockImplementation(() => new Promise<never>(() => {}));
  vi.mocked(fetchAreas).mockImplementation(() => new Promise<never>(() => {}));
  vi.mocked(updateCanvasMapDeviceAreas).mockResolvedValue({});
  vi.mocked(deleteDevice).mockResolvedValue(undefined);
  vi.mocked(removeDeviceFromCanvasMap).mockResolvedValue(undefined);
});

// --- Gap 11: BulkEditPanel typed errors ---

describe('BulkEditPanel — per-device error loop handles ServerError', () => {
  it('shows server error ref when a device update returns ServerError', async () => {
    const { updateDevice } = await import('../api/client');
    (updateDevice as ReturnType<typeof vi.fn>).mockRejectedValueOnce(
      new ServerError('internal error, ref: bulk001', 'bulk001'),
    );

    const devices = [mockDevice()];
    render(
      <BulkEditPanel devices={devices} onDevicesUpdated={vi.fn()} onDevicesDeleted={vi.fn()} />,
    );

    // Make a change so the save button is enabled: change the vendor
    const vendorSelect = screen.getByDisplayValue('MikroTik');
    fireEvent.change(vendorSelect, { target: { value: '' } });

    // Button text is "Apply to N Devices"
    fireEvent.click(screen.getByText('Apply to 1 Devices'));

    await waitFor(() => {
      expect(screen.getByText(/server error \(ref: bulk001\)/)).toBeInTheDocument();
    });
  });

  it('shows ValidationError message when a device update returns ValidationError', async () => {
    const { updateDevice } = await import('../api/client');
    (updateDevice as ReturnType<typeof vi.fn>).mockRejectedValueOnce(
      new ValidationError('invalid vendor name'),
    );

    const devices = [mockDevice()];
    render(
      <BulkEditPanel devices={devices} onDevicesUpdated={vi.fn()} onDevicesDeleted={vi.fn()} />,
    );

    const vendorSelect = screen.getByDisplayValue('MikroTik');
    fireEvent.change(vendorSelect, { target: { value: '' } });

    fireEvent.click(screen.getByText('Apply to 1 Devices'));

    await waitFor(() => {
      expect(screen.getByText(/invalid vendor name/)).toBeInTheDocument();
    });
  });
});

describe('BulkEditPanel — outer catch handles typed errors for multiple devices', () => {
  it('collects per-device ServerError refs and shows combined error message', async () => {
    const { updateDevice } = await import('../api/client');
    (updateDevice as ReturnType<typeof vi.fn>).mockRejectedValue(
      new ServerError('global server error, ref: g001', 'g001'),
    );

    const devices = [
      mockDevice({ id: 'dev-1' }),
      mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2' }),
    ];
    render(
      <BulkEditPanel devices={devices} onDevicesUpdated={vi.fn()} onDevicesDeleted={vi.fn()} />,
    );

    const vendorSelect = screen.getByDisplayValue('MikroTik');
    fireEvent.change(vendorSelect, { target: { value: '' } });

    fireEvent.click(screen.getByText('Apply to 2 Devices'));

    await waitFor(() => {
      // Errors are collected per-device and shown as combined message
      expect(screen.getByText(/server error \(ref: g001\)/)).toBeInTheDocument();
    });
  });
});

describe('BulkEditPanel — save button is disabled without changes', () => {
  it('save button is disabled when no fields have been changed', () => {
    const devices = [mockDevice()];
    render(
      <BulkEditPanel devices={devices} onDevicesUpdated={vi.fn()} onDevicesDeleted={vi.fn()} />,
    );

    // The apply button is disabled when hasChanges is false
    const applyBtn = screen.getByText('Apply to 1 Devices');
    expect(applyBtn).toBeDisabled();
  });
});

describe('BulkEditPanel — bulk save behavior', () => {
  it('preserves dirty edits when live device data refreshes for the same selection', () => {
    const devices = [
      mockDevice({ id: 'dev-1', hostname: 'router-01', ip: '10.0.0.1' }),
      mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2' }),
    ];
    const { rerender } = render(
      <BulkEditPanel devices={devices} onDevicesUpdated={vi.fn()} onDevicesDeleted={vi.fn()} />,
    );

    const [vendorSelect] = screen.getAllByRole('combobox');
    fireEvent.change(vendorSelect, { target: { value: '' } });

    rerender(
      <BulkEditPanel
        devices={devices.map((device) => ({ ...device, status: 'down' }))}
        onDevicesUpdated={vi.fn()}
        onDevicesDeleted={vi.fn()}
      />,
    );

    expect(screen.getAllByRole('combobox')[0]).toHaveValue('');
    expect(screen.getByText('Apply to 2 Devices')).not.toBeDisabled();
  });

  it('preserves the current update payload shape for each selected device', async () => {
    vi.mocked(checkPrometheusHealth).mockResolvedValueOnce({
      enabled: true,
      available: true,
      url: 'http://prometheus:9090',
    });
    const updateDeviceMock = vi.mocked(updateDevice);
    updateDeviceMock.mockImplementation(async (id, payload) => mockDevice({ id, ...payload }));

    render(
      <BulkEditPanel
        devices={[
          mockDevice({ id: 'dev-1', hostname: 'router-01', ip: '10.0.0.1' }),
          mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2' }),
        ]}
        onDevicesUpdated={vi.fn()}
        onDevicesDeleted={vi.fn()}
      />,
    );

    const [vendorSelect, metricsSourceSelect] = screen.getAllByRole('combobox');

    await waitFor(() => {
      expect(screen.getByRole('option', { name: 'Prometheus' })).not.toBeDisabled();
    });

    fireEvent.change(vendorSelect, { target: { value: '' } });
    fireEvent.change(metricsSourceSelect, { target: { value: 'prometheus' } });
    fireEvent.click(screen.getByText('Apply to 2 Devices'));

    await waitFor(() => {
      expect(updateDeviceMock).toHaveBeenCalledTimes(2);
    });

    expect(updateDeviceMock).toHaveBeenNthCalledWith('1', 'dev-1', {
      hostname: 'router-01',
      vendor: '',
      metrics_source: 'prometheus',
    });
    expect(updateDeviceMock).toHaveBeenNthCalledWith('2', 'dev-2', {
      hostname: 'router-02',
      vendor: '',
      metrics_source: 'prometheus',
    });
  });

  it('restores keep-current metrics source to a no-op state for mixed devices', async () => {
    const updateDeviceMock = vi.mocked(updateDevice);
    updateDeviceMock.mockImplementation(async (id, payload) => mockDevice({ id, ...payload }));

    render(
      <BulkEditPanel
        devices={[
          mockDevice({ id: 'dev-1', hostname: 'router-01', metrics_source: 'snmp' }),
          mockDevice({
            id: 'dev-2',
            hostname: 'router-02',
            ip: '10.0.0.2',
            metrics_source: 'prometheus',
          }),
        ]}
        onDevicesUpdated={vi.fn()}
        onDevicesDeleted={vi.fn()}
      />,
    );

    const [, metricsSourceSelect] = screen.getAllByRole('combobox');
    const applyButton = screen.getByText('Apply to 2 Devices');

    fireEvent.change(metricsSourceSelect, { target: { value: 'snmp' } });
    fireEvent.change(metricsSourceSelect, { target: { value: '' } });

    await waitFor(() => {
      expect(applyButton).toBeDisabled();
    });

    fireEvent.click(applyButton);

    expect(updateDeviceMock).not.toHaveBeenCalled();
  });

  it('shows mixed areas without preselected chips and saves only the user-edited areas', async () => {
    const updateDeviceMock = vi.mocked(updateDevice);
    const fetchAreasMock = vi.mocked(fetchAreas);
    updateDeviceMock.mockImplementation(async (id, payload) => mockDevice({ id, ...payload }));
    fetchAreasMock.mockResolvedValue([
      { id: 'area-1', name: 'Area 1', color: '#111111' },
      { id: 'area-2', name: 'Area 2', color: '#222222' },
      { id: 'area-3', name: 'Area 3', color: '#333333' },
    ]);

    render(
      <BulkEditPanel
        devices={[
          mockDevice({ id: 'dev-1', hostname: 'router-01', area_ids: ['area-1'] }),
          mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2', area_ids: ['area-2'] }),
        ]}
        onDevicesUpdated={vi.fn()}
        onDevicesDeleted={vi.fn()}
      />,
    );

    await waitFor(() => {
      expect(screen.getByText('Mixed')).toBeInTheDocument();
      expect(screen.queryByText('Area 1', { selector: 'span' })).not.toBeInTheDocument();
      expect(screen.queryByText('Area 2', { selector: 'span' })).not.toBeInTheDocument();
    });

    const [areaSelect] = screen.getAllByRole('combobox');
    fireEvent.change(areaSelect, { target: { value: 'area-3' } });
    fireEvent.click(screen.getByText('Apply to 2 Devices'));

    await waitFor(() => {
      expect(updateDeviceMock).toHaveBeenCalledTimes(2);
    });

    expect(updateDeviceMock).toHaveBeenNthCalledWith('1', 'dev-1', {
      hostname: 'router-01',
      area_ids: ['area-3'],
    });
    expect(updateDeviceMock).toHaveBeenNthCalledWith('2', 'dev-2', {
      hostname: 'router-02',
      area_ids: ['area-3'],
    });
  });

  it('updates area memberships through the map-scoped endpoint when bulk editing a saved map', async () => {
    const updateDeviceMock = vi.mocked(updateDevice);
    const updateCanvasMapDeviceAreasMock = vi.mocked(updateCanvasMapDeviceAreas);
    const onDevicesUpdated = vi.fn();

    render(
      <BulkEditPanel
        devices={[
          mockDevice({ id: 'dev-1', hostname: 'router-01', area_ids: ['area-1'] }),
          mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2', area_ids: ['area-1'] }),
        ]}
        areas={[
          { id: 'area-1', name: 'Original Area', color: '#111111' },
          { id: 'area-2', name: 'Duplicated Map Area', color: '#222222' },
        ]}
        mapContext={{ mapId: 'map-copy', mapName: 'Copy' }}
        onDevicesUpdated={onDevicesUpdated}
        onDevicesDeleted={vi.fn()}
      />,
    );

    const [areaSelect] = screen.getAllByRole('combobox');
    fireEvent.change(areaSelect, { target: { value: 'area-2' } });
    fireEvent.click(screen.getByText('Apply to 2 Devices'));

    await waitFor(() => {
      expect(updateCanvasMapDeviceAreasMock).toHaveBeenCalledTimes(1);
    });

    expect(updateCanvasMapDeviceAreasMock).toHaveBeenCalledWith('map-copy', {
      device_ids: ['dev-1', 'dev-2'],
      area_ids: ['area-1', 'area-2'],
    });
    expect(updateDeviceMock).not.toHaveBeenCalled();
    expect(onDevicesUpdated).toHaveBeenCalledWith([
      expect.objectContaining({ id: 'dev-1', area_ids: ['area-1', 'area-2'] }),
      expect.objectContaining({ id: 'dev-2', area_ids: ['area-1', 'area-2'] }),
    ]);
  });

  it('renders separate map removal and permanent delete actions for saved-map bulk edits', () => {
    render(
      <BulkEditPanel
        devices={[
          mockDevice({ id: 'dev-1', hostname: 'router-01', ip: '10.0.0.1' }),
          mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2' }),
        ]}
        mapContext={{ mapId: 'map-copy', mapName: 'Copy' }}
        onDevicesUpdated={vi.fn()}
        onDevicesDeleted={vi.fn()}
      />,
    );

    expect(screen.getByRole('button', { name: 'Remove 2 devices from this map' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Delete 2 devices everywhere' })).toBeVisible();
  });

  it('removes selected devices only from the current saved map during map-scoped bulk delete', async () => {
    const removeFromMapMock = vi.mocked(removeDeviceFromCanvasMap);
    const deleteDeviceMock = vi.mocked(deleteDevice);
    const onDevicesDeleted = vi.fn();

    render(
      <BulkEditPanel
        devices={[
          mockDevice({ id: 'dev-1', hostname: 'router-01', ip: '10.0.0.1' }),
          mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2' }),
        ]}
        mapContext={{ mapId: 'map-copy', mapName: 'Copy' }}
        onDevicesUpdated={vi.fn()}
        onDevicesDeleted={onDevicesDeleted}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Remove 2 devices from this map' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm remove from map' }));

    await waitFor(() => {
      expect(removeFromMapMock).toHaveBeenCalledTimes(2);
    });

    expect(removeFromMapMock).toHaveBeenNthCalledWith(1, 'map-copy', 'dev-1');
    expect(removeFromMapMock).toHaveBeenNthCalledWith(2, 'map-copy', 'dev-2');
    expect(deleteDeviceMock).not.toHaveBeenCalled();
    expect(onDevicesDeleted).toHaveBeenCalled();
  });

  it('can permanently delete selected devices from a saved-map bulk edit', async () => {
    const removeFromMapMock = vi.mocked(removeDeviceFromCanvasMap);
    const deleteDeviceMock = vi.mocked(deleteDevice);
    const onDevicesDeleted = vi.fn();

    render(
      <BulkEditPanel
        devices={[
          mockDevice({ id: 'dev-1', hostname: 'router-01', ip: '10.0.0.1' }),
          mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2' }),
        ]}
        mapContext={{ mapId: 'map-copy', mapName: 'Copy' }}
        onDevicesUpdated={vi.fn()}
        onDevicesDeleted={onDevicesDeleted}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Delete 2 devices everywhere' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm delete everywhere' }));

    await waitFor(() => {
      expect(deleteDeviceMock).toHaveBeenCalledTimes(2);
    });

    expect(deleteDeviceMock).toHaveBeenNthCalledWith(1, 'dev-1');
    expect(deleteDeviceMock).toHaveBeenNthCalledWith(2, 'dev-2');
    expect(removeFromMapMock).not.toHaveBeenCalled();
    expect(onDevicesDeleted).toHaveBeenCalled();
  });

  it('keeps panel open, calls onPartialDevicesDeleted, and preserves the error banner after shrinking devices', async () => {
    const deleteDeviceMock = vi.mocked(deleteDevice);
    deleteDeviceMock.mockResolvedValueOnce(undefined);
    deleteDeviceMock.mockRejectedValueOnce(new Error('Device locked'));
    const onDevicesDeleted = vi.fn();
    const device1 = mockDevice({ id: 'dev-1', hostname: 'router-01', ip: '10.0.0.1' });
    const device2 = mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2' });
    const onPartialDevicesDeleted = vi.fn();

    const { rerender } = render(
      <BulkEditPanel
        devices={[device1, device2]}
        onDevicesUpdated={vi.fn()}
        onDevicesDeleted={onDevicesDeleted}
        onPartialDevicesDeleted={onPartialDevicesDeleted}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Delete 2 devices everywhere' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm delete everywhere' }));

    await waitFor(() => {
      expect(deleteDeviceMock).toHaveBeenCalledTimes(2);
      expect(screen.getByRole('alert')).toHaveTextContent('1 of 2 deletes failed');
    });
    expect(onDevicesDeleted).not.toHaveBeenCalled();
    expect(onPartialDevicesDeleted).toHaveBeenCalledWith(['dev-1']);

    // Simulate CanvasPanels shrinking the selection to the remaining failed device.
    rerender(
      <BulkEditPanel
        devices={[device2]}
        onDevicesUpdated={vi.fn()}
        onDevicesDeleted={onDevicesDeleted}
        onPartialDevicesDeleted={onPartialDevicesDeleted}
      />,
    );

    expect(screen.getByRole('alert')).toHaveTextContent('1 of 2 deletes failed');
  });

  it('caps bulk update concurrency at 6 in-flight requests', async () => {
    const devices = Array.from({ length: 12 }, (_, idx) =>
      mockDevice({ id: `dev-${idx + 1}`, hostname: `router-${idx + 1}`, ip: `10.0.0.${idx + 1}` }),
    );
    let active = 0;
    let maxActive = 0;
    vi.mocked(updateDevice).mockImplementation(async (id, payload) => {
      active += 1;
      maxActive = Math.max(maxActive, active);
      await new Promise((resolve) => setTimeout(resolve, 10));
      active -= 1;
      return mockDevice({ id, ...payload });
    });

    render(
      <BulkEditPanel devices={devices} onDevicesUpdated={vi.fn()} onDevicesDeleted={vi.fn()} />,
    );

    const [vendorSelect] = screen.getAllByRole('combobox');
    fireEvent.change(vendorSelect, { target: { value: '' } });
    fireEvent.click(screen.getByText('Apply to 12 Devices'));

    await waitFor(() => {
      expect(vi.mocked(updateDevice)).toHaveBeenCalledTimes(12);
    });
    expect(maxActive).toBeLessThanOrEqual(6);
  });

  it('only updates map areas for devices whose global update succeeded and keeps dirty fields on partial failure', async () => {
    const updateDeviceMock = vi.mocked(updateDevice);
    const updateMapAreasMock = vi.mocked(updateCanvasMapDeviceAreas);
    const onDevicesUpdated = vi.fn();
    updateDeviceMock
      .mockResolvedValueOnce(mockDevice({ id: 'dev-1', vendor: '' }))
      .mockRejectedValueOnce(new Error('router-02 offline'));

    render(
      <BulkEditPanel
        devices={[
          mockDevice({ id: 'dev-1', hostname: 'router-01', area_ids: [] }),
          mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2', area_ids: [] }),
        ]}
        areas={[{ id: 'area-1', name: 'Core', color: '#111111' }]}
        mapContext={{ mapId: 'map-1', mapName: 'Backbone' }}
        onDevicesUpdated={onDevicesUpdated}
        onDevicesDeleted={vi.fn()}
      />,
    );

    const [areaSelect, vendorSelect] = screen.getAllByRole('combobox');
    fireEvent.change(areaSelect, { target: { value: 'area-1' } });
    fireEvent.change(vendorSelect, { target: { value: '' } });
    fireEvent.click(screen.getByText('Apply to 2 Devices'));

    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent('1 of 2 updates failed');
    });

    expect(updateMapAreasMock).toHaveBeenCalledWith('map-1', {
      device_ids: ['dev-1'],
      area_ids: ['area-1'],
    });
    expect(onDevicesUpdated).toHaveBeenCalledWith([
      expect.objectContaining({ id: 'dev-1', area_ids: ['area-1'] }),
    ]);
    expect(screen.queryByText('Saved')).not.toBeInTheDocument();
    expect(screen.getByText('Apply to 2 Devices')).not.toBeDisabled();
  });

  it('calls onDevicesUpdated with succeeded global devices even when map area step throws', async () => {
    const updateDeviceMock = vi.mocked(updateDevice);
    const updateMapAreasMock = vi.mocked(updateCanvasMapDeviceAreas);
    const onDevicesUpdated = vi.fn();
    updateDeviceMock.mockImplementation(async (id, payload) => mockDevice({ id, ...payload }));
    updateMapAreasMock.mockRejectedValueOnce(new Error('area permission denied'));

    render(
      <BulkEditPanel
        devices={[
          mockDevice({ id: 'dev-1', hostname: 'router-01', area_ids: [] }),
          mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2', area_ids: [] }),
        ]}
        areas={[{ id: 'area-1', name: 'Core', color: '#111111' }]}
        mapContext={{ mapId: 'map-1', mapName: 'Backbone' }}
        onDevicesUpdated={onDevicesUpdated}
        onDevicesDeleted={vi.fn()}
      />,
    );

    const [areaSelect, vendorSelect] = screen.getAllByRole('combobox');
    fireEvent.change(areaSelect, { target: { value: 'area-1' } });
    fireEvent.change(vendorSelect, { target: { value: '' } });
    fireEvent.click(screen.getByText('Apply to 2 Devices'));

    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent(
        'Device settings updated, but map area update failed: area permission denied',
      );
    });
    expect(onDevicesUpdated).toHaveBeenCalledWith([
      expect.objectContaining({ id: 'dev-1', vendor: '' }),
      expect.objectContaining({ id: 'dev-2', vendor: '' }),
    ]);
    expect(screen.queryByText('Saved')).not.toBeInTheDocument();
    expect(screen.getByText('Apply to 2 Devices')).not.toBeDisabled();
  });

  it('reflects Prometheus checking and unavailable states in Metrics Source options', async () => {
    let resolveHealth: (result: { enabled: boolean; available: boolean; url: string }) => void =
      () => {};
    vi.mocked(checkPrometheusHealth).mockReturnValueOnce(
      new Promise((resolve) => {
        resolveHealth = resolve;
      }),
    );

    render(
      <BulkEditPanel
        devices={[
          mockDevice({ id: 'dev-1' }),
          mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2' }),
        ]}
        onDevicesUpdated={vi.fn()}
        onDevicesDeleted={vi.fn()}
      />,
    );

    expect(screen.getByRole('option', { name: 'Prometheus (checking…)' })).toBeDisabled();

    await act(async () => {
      resolveHealth({ enabled: false, available: false, url: '' });
    });

    expect(screen.getByRole('option', { name: 'Prometheus (unavailable)' })).toBeDisabled();
    expect(
      screen.getByText(
        'Prometheus is not configured or unreachable. Only SNMP Direct is available.',
      ),
    ).toBeInTheDocument();

    const [, metricsSourceSelect] = screen.getAllByRole('combobox');
    fireEvent.change(metricsSourceSelect, { target: { value: 'prometheus' } });
    expect(screen.getByText('Apply to 2 Devices')).toBeDisabled();
  });

  it('clears saved indicator timer on unmount and ignores stale save after selection change', async () => {
    let resolveUpdate: (device: Device) => void = () => {};
    vi.mocked(updateDevice).mockReturnValueOnce(
      new Promise<Device>((resolve) => {
        resolveUpdate = resolve;
      }),
    );
    const onDevicesUpdated = vi.fn();

    const { rerender, unmount } = render(
      <BulkEditPanel
        devices={[mockDevice({ id: 'dev-1' })]}
        onDevicesUpdated={onDevicesUpdated}
        onDevicesDeleted={vi.fn()}
      />,
    );

    const [vendorSelect] = screen.getAllByRole('combobox');
    fireEvent.change(vendorSelect, { target: { value: '' } });
    fireEvent.click(screen.getByText('Apply to 1 Devices'));

    rerender(
      <BulkEditPanel
        devices={[mockDevice({ id: 'dev-2', hostname: 'router-02', vendor: 'mikrotik' })]}
        onDevicesUpdated={onDevicesUpdated}
        onDevicesDeleted={vi.fn()}
      />,
    );

    await act(async () => {
      resolveUpdate(mockDevice({ id: 'dev-1', vendor: '' }));
    });

    expect(onDevicesUpdated).not.toHaveBeenCalled();
    expect(screen.getAllByRole('combobox')[0]).toHaveValue('mikrotik');
    unmount();
  });

  it('clears the saved indicator timeout on unmount after a successful save', async () => {
    vi.useFakeTimers();
    const clearTimeoutSpy = vi.spyOn(window, 'clearTimeout');
    try {
      vi.mocked(updateDevice).mockResolvedValueOnce(mockDevice({ id: 'dev-1', vendor: '' }));
      const { unmount } = render(
        <BulkEditPanel
          devices={[mockDevice({ id: 'dev-1' })]}
          onDevicesUpdated={vi.fn()}
          onDevicesDeleted={vi.fn()}
        />,
      );

      const [vendorSelect] = screen.getAllByRole('combobox');
      fireEvent.change(vendorSelect, { target: { value: '' } });
      await act(async () => {
        fireEvent.click(screen.getByText('Apply to 1 Devices'));
        await Promise.resolve();
        await Promise.resolve();
      });

      expect(screen.getByText('Saved')).toBeInTheDocument();
      clearTimeoutSpy.mockClear();
      unmount();
      expect(clearTimeoutSpy).toHaveBeenCalled();
    } finally {
      clearTimeoutSpy.mockRestore();
      vi.useRealTimers();
    }
  });
});
