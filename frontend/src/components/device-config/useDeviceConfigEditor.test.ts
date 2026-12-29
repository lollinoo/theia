/**
 * Exercises use device config editor device configuration behavior so refactors preserve the documented contract.
 */
import { act, renderHook, waitFor } from '@testing-library/react';
import type { FormEvent } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import { ServerError } from '../../api/errors';
import type { Device, SNMPProfile } from '../../types/api';
import { useDeviceConfigEditor } from './useDeviceConfigEditor';

const apiMocks = vi.hoisted(() => ({
  revealSNMPProfile: vi.fn(),
  updateCanvasMapDeviceAreas: vi.fn(),
  updateCanvasMapDeviceVisualColor: vi.fn(),
  updateDevice: vi.fn(),
}));

vi.mock('../../api/client', () => apiMocks);

function mockDevice(overrides: Partial<Device> = {}): Device {
  return {
    id: 'dev-1',
    hostname: 'router-01',
    ip: '10.0.0.1',
    notes: null,
    device_type: 'router',
    poll_class: 'core',
    poll_interval_override: null,
    polling_enabled: true,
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
    topology_discovery_mode: 'inherit',
    effective_topology_discovery_mode: 'off',
    topology_bootstrap_state: 'idle',
    last_topology_discovery_at: null,
    last_topology_discovery_result: '',
    area_ids: [],
    ...overrides,
  };
}

function renderEditor(
  options: {
    device?: Device;
    readOnly?: boolean;
    isVirtual?: boolean;
    mapContext?: { mapId: string; mapName: string };
    onDeviceUpdated?: (updated: Device) => void;
  } = {},
) {
  return renderHook(
    (props) =>
      useDeviceConfigEditor({
        device: props.device,
        readOnly: props.readOnly ?? false,
        isVirtual: props.isVirtual,
        mapContext: props.mapContext,
        onDeviceUpdated: props.onDeviceUpdated,
      }),
    {
      initialProps: {
        device: options.device ?? mockDevice(),
        readOnly: options.readOnly,
        isVirtual: options.isVirtual,
        mapContext: options.mapContext,
        onDeviceUpdated: options.onDeviceUpdated ?? vi.fn(),
      },
    },
  );
}

function submitEvent() {
  return { preventDefault: vi.fn() } as unknown as FormEvent;
}

function deferred<T>() {
  let resolve: (value: T) => void = () => {};
  let reject: (reason?: unknown) => void = () => {};
  const promise = new Promise<T>((promiseResolve, promiseReject) => {
    resolve = promiseResolve;
    reject = promiseReject;
  });
  return { promise, resolve, reject };
}

describe('useDeviceConfigEditor', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    apiMocks.updateDevice.mockResolvedValue(mockDevice());
    apiMocks.updateCanvasMapDeviceAreas.mockResolvedValue({});
    apiMocks.updateCanvasMapDeviceVisualColor.mockResolvedValue({});
  });

  it('preserves in-progress edits when area IDs are returned in a different order', () => {
    const { result, rerender } = renderEditor({
      device: mockDevice({
        area_ids: ['area-1', 'area-2'],
        tags: { display_name: 'Core router' },
      }),
    });

    act(() => {
      result.current.updateForm({ displayName: 'Unsaved local edit' });
      result.current.setFieldError('displayName', 'Display name is too long');
    });

    rerender({
      device: mockDevice({
        area_ids: ['area-2', 'area-1'],
        tags: { display_name: 'Core router' },
      }),
      readOnly: false,
      isVirtual: undefined,
      mapContext: undefined,
      onDeviceUpdated: vi.fn(),
    });

    expect(result.current.form.displayName).toBe('Unsaved local edit');
    expect(result.current.fieldErrors['displayName']).toBe('Display name is too long');
  });

  it('preserves dirty form edits on external config updates and exposes reload/dismiss actions', () => {
    const { result, rerender } = renderEditor({
      device: mockDevice({ tags: { display_name: 'Core router' } }),
    });

    act(() => {
      result.current.updateForm({ displayName: 'Unsaved local edit' });
      result.current.setFieldError('displayName', 'Display name is too long');
    });

    rerender({
      device: mockDevice({ status: 'down', tags: { display_name: 'Core router' } }),
      readOnly: false,
      isVirtual: undefined,
      mapContext: undefined,
      onDeviceUpdated: vi.fn(),
    });

    expect(result.current.form.displayName).toBe('Unsaved local edit');
    expect(result.current.fieldErrors['displayName']).toBe('Display name is too long');
    expect(result.current.externalUpdateAvailable).toBe(false);

    rerender({
      device: mockDevice({ tags: { display_name: 'Distribution router' } }),
      readOnly: false,
      isVirtual: undefined,
      mapContext: undefined,
      onDeviceUpdated: vi.fn(),
    });

    expect(result.current.form.displayName).toBe('Unsaved local edit');
    expect(result.current.fieldErrors['displayName']).toBe('Display name is too long');
    expect(result.current.externalUpdateAvailable).toBe(true);

    act(() => {
      result.current.dismissExternalUpdate();
    });

    expect(result.current.form.displayName).toBe('Unsaved local edit');
    expect(result.current.externalUpdateAvailable).toBe(false);

    rerender({
      device: mockDevice({ tags: { display_name: 'Edge router' } }),
      readOnly: false,
      isVirtual: undefined,
      mapContext: undefined,
      onDeviceUpdated: vi.fn(),
    });

    expect(result.current.externalUpdateAvailable).toBe(true);

    act(() => {
      result.current.reloadExternalUpdate();
    });

    expect(result.current.form.displayName).toBe('Edge router');
    expect(result.current.fieldErrors).toEqual({});
    expect(result.current.externalUpdateAvailable).toBe(false);
  });

  it('automatically syncs external config updates when the form is clean', () => {
    const { result, rerender } = renderEditor({
      device: mockDevice({ tags: { display_name: 'Core router' } }),
    });

    rerender({
      device: mockDevice({ tags: { display_name: 'Distribution router' } }),
      readOnly: false,
      isVirtual: undefined,
      mapContext: undefined,
      onDeviceUpdated: vi.fn(),
    });

    expect(result.current.form.displayName).toBe('Distribution router');
    expect(result.current.externalUpdateAvailable).toBe(false);
  });

  it('blocks save on validation errors and does not call updateDevice', async () => {
    const { result } = renderEditor();

    act(() => {
      result.current.updateForm({ ip: '' });
    });

    await act(async () => {
      await result.current.handleEditSave(submitEvent());
    });

    expect(result.current.fieldErrors['ip']).toBe('IP address or hostname is required');
    expect(apiMocks.updateDevice).not.toHaveBeenCalled();
  });

  it('skips global updateDevice when only map-scoped areas change', async () => {
    const onDeviceUpdated = vi.fn();
    const { result } = renderEditor({
      mapContext: { mapId: 'map-1', mapName: 'Backbone' },
      onDeviceUpdated,
    });

    act(() => {
      result.current.updateForm({ areaIds: ['area-1'] });
    });

    await act(async () => {
      await result.current.handleEditSave(submitEvent());
    });

    expect(apiMocks.updateDevice).not.toHaveBeenCalled();
    expect(apiMocks.updateCanvasMapDeviceAreas).toHaveBeenCalledWith('map-1', {
      device_ids: ['dev-1'],
      area_ids: ['area-1'],
    });
    expect(onDeviceUpdated).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'dev-1', area_ids: ['area-1'] }),
    );
  });

  it('saves physical global fields and map-scoped areas without sending global area_ids', async () => {
    const onDeviceUpdated = vi.fn();
    const updatedDevice = mockDevice({ notes: 'Updated globally' });
    apiMocks.updateDevice.mockResolvedValueOnce(updatedDevice);
    const { result } = renderEditor({
      mapContext: { mapId: 'map-1', mapName: 'Backbone' },
      onDeviceUpdated,
    });

    act(() => {
      result.current.updateForm({ notes: 'Updated globally', areaIds: ['area-1'] });
    });

    await act(async () => {
      await result.current.handleEditSave(submitEvent());
    });

    expect(apiMocks.updateDevice).toHaveBeenCalledWith(
      'dev-1',
      expect.not.objectContaining({ area_ids: expect.anything() }),
    );
    expect(apiMocks.updateCanvasMapDeviceAreas).toHaveBeenCalledWith('map-1', {
      device_ids: ['dev-1'],
      area_ids: ['area-1'],
    });
    expect(onDeviceUpdated).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'dev-1', notes: 'Updated globally', area_ids: ['area-1'] }),
    );
  });

  it('updates device probe ports in map-scope even when only probe ports changed', async () => {
    const onDeviceUpdated = vi.fn();
    const updatedDevice = mockDevice({ probe_ports: [22, 8080] });
    apiMocks.updateDevice.mockResolvedValueOnce(updatedDevice);
    const { result } = renderEditor({
      device: mockDevice({ probe_ports: [22, 8291, 443] }),
      mapContext: { mapId: 'map-1', mapName: 'Backbone' },
      onDeviceUpdated,
    });

    act(() => {
      result.current.updateForm({ probePorts: '22,8080' });
    });

    await act(async () => {
      await result.current.handleEditSave(submitEvent());
    });

    expect(apiMocks.updateDevice).toHaveBeenCalledWith(
      'dev-1',
      expect.objectContaining({
        probe_ports: [22, 8080],
      }),
    );
    expect(onDeviceUpdated).toHaveBeenCalledWith(expect.objectContaining(updatedDevice));
  });

  it('updates map-scoped additional address probe ports', async () => {
    const onDeviceUpdated = vi.fn();
    const updatedDevice = mockDevice({
      addresses: [
        {
          id: 'addr-primary',
          device_id: 'dev-1',
          address: '10.0.0.1',
          label: '',
          role: 'primary',
          is_primary: true,
          priority: 0,
          probe_ports: null,
        },
        {
          id: 'addr-backup',
          device_id: 'dev-1',
          address: '192.0.2.10',
          label: 'OOB',
          role: 'backup',
          is_primary: false,
          priority: 10,
          probe_ports: [4444],
        },
      ],
    });
    apiMocks.updateDevice.mockResolvedValueOnce(updatedDevice);
    const { result } = renderEditor({
      device: mockDevice({
        addresses: [
          {
            id: 'addr-primary',
            device_id: 'dev-1',
            address: '10.0.0.1',
            label: '',
            role: 'primary',
            is_primary: true,
            priority: 0,
            probe_ports: [22],
          },
          {
            id: 'addr-backup',
            device_id: 'dev-1',
            address: '192.0.2.10',
            label: 'OOB',
            role: 'backup',
            is_primary: false,
            priority: 10,
            probe_ports: [2222],
          },
        ],
      }),
      mapContext: { mapId: 'map-1', mapName: 'Backbone' },
      onDeviceUpdated,
    });

    act(() => {
      result.current.updateForm({
        additionalAddresses: [
          { ...result.current.form.additionalAddresses[0], probePorts: '4444' },
        ],
      });
    });

    await act(async () => {
      await result.current.handleEditSave(submitEvent());
    });

    expect(apiMocks.updateDevice).toHaveBeenCalledWith(
      'dev-1',
      expect.objectContaining({
        addresses: expect.arrayContaining([
          {
            address: '10.0.0.1',
            role: 'primary',
            is_primary: true,
            priority: 0,
          },
          {
            address: '192.0.2.10',
            role: 'backup',
            label: 'OOB',
            is_primary: false,
            priority: 10,
            probe_ports: [4444],
          },
        ]),
      }),
    );
    expect(onDeviceUpdated).toHaveBeenCalledWith(expect.objectContaining(updatedDevice));
  });

  it('submits address replacement when additional address rows change', async () => {
    const onDeviceUpdated = vi.fn();
    const updatedDevice = mockDevice({
      addresses: [
        {
          id: 'addr-primary',
          device_id: 'dev-1',
          address: '10.0.0.1',
          label: '',
          role: 'primary',
          is_primary: true,
          priority: 0,
        },
        {
          id: 'addr-backup',
          device_id: 'dev-1',
          address: '192.0.2.10',
          label: 'OOB',
          role: 'backup',
          is_primary: false,
          priority: 10,
        },
      ],
    });
    apiMocks.updateDevice.mockResolvedValueOnce(updatedDevice);
    const { result } = renderEditor({ onDeviceUpdated });

    act(() => {
      result.current.updateForm({
        additionalAddresses: [{ address: '192.0.2.10', role: 'backup', label: 'OOB' }],
      });
    });

    await act(async () => {
      await result.current.handleEditSave(submitEvent());
    });

    expect(apiMocks.updateDevice).toHaveBeenCalledWith(
      'dev-1',
      expect.objectContaining({
        addresses: [
          {
            address: '10.0.0.1',
            role: 'primary',
            is_primary: true,
            priority: 0,
          },
          {
            address: '192.0.2.10',
            role: 'backup',
            label: 'OOB',
            is_primary: false,
            priority: 10,
          },
        ],
      }),
    );
    expect(onDeviceUpdated).toHaveBeenCalledWith(updatedDevice);
  });

  it('continues map-scoped save after mid-save WebSocket config and polling updates', async () => {
    const save = deferred<Device>();
    const onDeviceUpdated = vi.fn();
    apiMocks.updateDevice.mockReturnValueOnce(save.promise);
    const { result, rerender } = renderEditor({
      device: mockDevice({ area_ids: [], notes: null }),
      mapContext: { mapId: 'map-1', mapName: 'Backbone' },
      onDeviceUpdated,
    });

    act(() => {
      result.current.updateForm({ notes: 'New note', areaIds: ['area-1'] });
    });

    let savePromise: Promise<void> | undefined;
    act(() => {
      savePromise = result.current.handleEditSave(submitEvent());
    });

    expect(apiMocks.updateDevice).toHaveBeenCalledWith(
      'dev-1',
      expect.not.objectContaining({ area_ids: expect.anything() }),
    );

    // Simulate a WebSocket update arriving mid-save changing deviceConfigSyncKey
    rerender({
      device: mockDevice({
        area_ids: [],
        notes: 'New note',
        poll_interval_override: 60,
        polling_enabled: false,
      }),
      readOnly: false,
      isVirtual: undefined,
      mapContext: { mapId: 'map-1', mapName: 'Backbone' },
      onDeviceUpdated,
    });

    await act(async () => {
      save.resolve(mockDevice({ area_ids: [], notes: 'New note' }));
      await savePromise;
    });

    expect(apiMocks.updateCanvasMapDeviceAreas).toHaveBeenCalledWith('map-1', {
      device_ids: ['dev-1'],
      area_ids: ['area-1'],
    });
    expect(onDeviceUpdated).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'dev-1', notes: 'New note', area_ids: ['area-1'] }),
    );
  });

  it('still executes Step 2 areas and Step 3 visual color when a WS update fires mid-save', async () => {
    const save = deferred<Device>();
    const onDeviceUpdated = vi.fn();
    apiMocks.updateDevice.mockReturnValueOnce(save.promise);
    const virtualDevice = mockDevice({
      device_type: 'virtual',
      ip: '',
      metrics_source: 'none',
      tags: { display_name: 'Cloud A', virtual_subtype: 'cloud' },
      area_ids: [],
      map_visual_color: null,
    });
    const { result, rerender } = renderEditor({
      device: virtualDevice,
      isVirtual: true,
      mapContext: { mapId: 'map-1', mapName: 'Backbone' },
      onDeviceUpdated,
    });

    act(() => {
      result.current.updateForm({ displayName: 'Cloud B', areaIds: ['area-2'] });
      result.current.updateVirtual({ visualColor: '#FF00AA' });
    });

    let savePromise: Promise<void> | undefined;
    act(() => {
      savePromise = result.current.handleEditSave(submitEvent());
    });

    rerender({
      device: {
        ...virtualDevice,
        tags: { display_name: 'Cloud B', virtual_subtype: 'cloud' },
      },
      readOnly: false,
      isVirtual: true,
      mapContext: { mapId: 'map-1', mapName: 'Backbone' },
      onDeviceUpdated,
    });

    await act(async () => {
      save.resolve({
        ...virtualDevice,
        tags: { display_name: 'Cloud B', virtual_subtype: 'cloud' },
      });
      await savePromise;
    });

    expect(apiMocks.updateCanvasMapDeviceAreas).toHaveBeenCalledWith('map-1', {
      device_ids: ['dev-1'],
      area_ids: ['area-2'],
    });
    expect(apiMocks.updateCanvasMapDeviceVisualColor).toHaveBeenCalledWith('map-1', 'dev-1', {
      visual_color: '#FF00AA',
    });
    expect(onDeviceUpdated).toHaveBeenCalledWith(
      expect.objectContaining({ area_ids: ['area-2'], map_visual_color: '#FF00AA' }),
    );
  });

  it('invokes onDeviceUpdated with persisted global device and reports partial-save error when Step 2 fails', async () => {
    const onDeviceUpdated = vi.fn();
    const updatedGlobal = mockDevice({ notes: 'Saved note', area_ids: [] });
    apiMocks.updateDevice.mockResolvedValueOnce(updatedGlobal);
    apiMocks.updateCanvasMapDeviceAreas.mockRejectedValueOnce(new Error('map locked'));

    const { result } = renderEditor({
      mapContext: { mapId: 'map-1', mapName: 'Backbone' },
      onDeviceUpdated,
    });

    act(() => {
      result.current.updateForm({ notes: 'Saved note', areaIds: ['area-1'] });
    });

    await act(async () => {
      await result.current.handleEditSave(submitEvent());
    });

    expect(onDeviceUpdated).toHaveBeenCalledWith(updatedGlobal);
    expect(result.current.editError).toBe(
      'Device settings were saved, but updating map areas failed: map locked',
    );
    expect(result.current.editSaved).toBe(false);
    expect(result.current.form.areaIds).toEqual(['area-1']);
  });

  it('saves virtual map-scoped visual color without a global update when only color changed', async () => {
    const onDeviceUpdated = vi.fn();
    const virtualDevice = mockDevice({
      device_type: 'virtual',
      ip: '',
      metrics_source: 'none',
      tags: { display_name: 'Virtual cloud', virtual_subtype: 'cloud' },
      map_visual_color: '#123ABC',
    });
    const { result } = renderEditor({
      device: virtualDevice,
      isVirtual: true,
      mapContext: { mapId: 'map-1', mapName: 'Backbone' },
      onDeviceUpdated,
    });

    act(() => {
      result.current.updateVirtual({ visualColor: null });
    });

    await act(async () => {
      await result.current.handleEditSave(submitEvent());
    });

    expect(apiMocks.updateDevice).not.toHaveBeenCalled();
    expect(apiMocks.updateCanvasMapDeviceVisualColor).toHaveBeenCalledWith('map-1', 'dev-1', {
      visual_color: null,
    });
    expect(onDeviceUpdated).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'dev-1', map_visual_color: null }),
    );
  });

  it('maps ServerError to sanitized editError with correlation ref', async () => {
    apiMocks.updateDevice.mockRejectedValueOnce(new ServerError('raw internal failure', 'dc001'));
    const { result } = renderEditor();

    await act(async () => {
      await result.current.handleEditSave(submitEvent());
    });

    expect(result.current.editError).toBe('Something went wrong (ref: dc001)');
  });

  it('ignores a stale successful save after switching devices while a current save is pending', async () => {
    const firstSave = deferred<Device>();
    const secondSave = deferred<Device>();
    const onDeviceUpdated = vi.fn();
    apiMocks.updateDevice
      .mockReturnValueOnce(firstSave.promise)
      .mockReturnValueOnce(secondSave.promise);
    const { result, rerender } = renderEditor({
      device: mockDevice({ id: 'dev-1', hostname: 'router-01' }),
      onDeviceUpdated,
    });

    let firstSavePromise: Promise<void> | undefined;
    act(() => {
      firstSavePromise = result.current.handleEditSave(submitEvent());
    });

    rerender({
      device: mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2' }),
      readOnly: false,
      isVirtual: undefined,
      mapContext: undefined,
      onDeviceUpdated,
    });

    let secondSavePromise: Promise<void> | undefined;
    act(() => {
      secondSavePromise = result.current.handleEditSave(submitEvent());
    });

    await act(async () => {
      firstSave.resolve(mockDevice({ id: 'dev-1', hostname: 'router-01-updated' }));
      await firstSavePromise;
    });

    expect(onDeviceUpdated).not.toHaveBeenCalled();
    expect(result.current.editSaved).toBe(false);
    expect(result.current.editError).toBeNull();
    expect(result.current.editLoading).toBe(true);

    await act(async () => {
      secondSave.resolve(mockDevice({ id: 'dev-2', hostname: 'router-02-updated' }));
      await secondSavePromise;
    });

    expect(onDeviceUpdated).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'dev-2', hostname: 'router-02-updated' }),
    );
    expect(result.current.editSaved).toBe(true);
    expect(result.current.editLoading).toBe(false);
  });

  it('ignores a stale save error after switching devices', async () => {
    const firstSave = deferred<Device>();
    const onDeviceUpdated = vi.fn();
    apiMocks.updateDevice.mockReturnValueOnce(firstSave.promise);
    const { result, rerender } = renderEditor({
      device: mockDevice({ id: 'dev-1', hostname: 'router-01' }),
      onDeviceUpdated,
    });

    let firstSavePromise: Promise<void> | undefined;
    act(() => {
      firstSavePromise = result.current.handleEditSave(submitEvent());
    });

    rerender({
      device: mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2' }),
      readOnly: false,
      isVirtual: undefined,
      mapContext: undefined,
      onDeviceUpdated,
    });

    await act(async () => {
      firstSave.reject(new Error('stale save failed'));
      await firstSavePromise;
    });

    expect(onDeviceUpdated).not.toHaveBeenCalled();
    expect(result.current.editError).toBeNull();
    expect(result.current.editSaved).toBe(false);
  });

  it('applies a revealed SNMP profile with the device config purpose string', async () => {
    const profile: SNMPProfile = {
      id: 'profile-1',
      name: 'Core v3',
      description: '',
      snmp: {
        version: '3',
        username: 'snmp-user',
        security_level: 'authPriv',
        auth_protocol: 'SHA',
        auth_password: 'auth-secret',
        priv_protocol: 'AES',
        priv_password: 'priv-secret',
      },
      created_at: '',
      updated_at: '',
    };
    apiMocks.revealSNMPProfile.mockResolvedValueOnce(profile);
    const { result } = renderEditor();

    await act(async () => {
      await result.current.applyProfile('profile-1');
    });

    expect(apiMocks.revealSNMPProfile).toHaveBeenCalledWith(
      'profile-1',
      'apply SNMP profile to device config',
    );
    await waitFor(() => {
      expect(result.current.form.snmp).toMatchObject({
        version: '3',
        username: 'snmp-user',
        authPassword: 'auth-secret',
        privPassword: 'priv-secret',
      });
    });
  });

  it('ignores a revealed SNMP profile when the editor switches devices before reveal completes', async () => {
    let resolveProfile: (profile: SNMPProfile) => void = () => {};
    const profile: SNMPProfile = {
      id: 'profile-1',
      name: 'Core v3',
      description: '',
      snmp: {
        version: '3',
        username: 'snmp-user',
        security_level: 'authPriv',
        auth_protocol: 'SHA',
        auth_password: 'auth-secret',
        priv_protocol: 'AES',
        priv_password: 'priv-secret',
      },
      created_at: '',
      updated_at: '',
    };
    apiMocks.revealSNMPProfile.mockReturnValueOnce(
      new Promise<SNMPProfile>((resolve) => {
        resolveProfile = resolve;
      }),
    );
    const { result, rerender } = renderEditor({
      device: mockDevice({ id: 'dev-1', hostname: 'router-01' }),
    });

    let applyPromise: Promise<void> | undefined;
    act(() => {
      applyPromise = result.current.applyProfile('profile-1');
    });

    rerender({
      device: mockDevice({ id: 'dev-2', hostname: 'router-02' }),
      readOnly: false,
      isVirtual: undefined,
      mapContext: undefined,
      onDeviceUpdated: vi.fn(),
    });

    await act(async () => {
      resolveProfile(profile);
      await applyPromise;
    });

    expect(result.current.form.hostname).toBe('router-02');
    expect(result.current.form.snmp.username).toBe('');
    expect(result.current.form.snmp.authPassword).toBe('');
    expect(result.current.form.snmp.privPassword).toBe('');
  });

  it('keeps the second SNMP profile when the first reveal resolves last', async () => {
    let resolveFirstProfile: (profile: SNMPProfile) => void = () => {};
    let resolveSecondProfile: (profile: SNMPProfile) => void = () => {};
    const firstProfile: SNMPProfile = {
      id: 'profile-1',
      name: 'Core v3',
      description: '',
      snmp: {
        version: '3',
        username: 'first-user',
        security_level: 'authPriv',
        auth_protocol: 'SHA',
        auth_password: 'first-auth-secret',
        priv_protocol: 'AES',
        priv_password: 'first-priv-secret',
      },
      created_at: '',
      updated_at: '',
    };
    const secondProfile: SNMPProfile = {
      id: 'profile-2',
      name: 'Distribution v3',
      description: '',
      snmp: {
        version: '3',
        username: 'second-user',
        security_level: 'authPriv',
        auth_protocol: 'SHA',
        auth_password: 'second-auth-secret',
        priv_protocol: 'AES',
        priv_password: 'second-priv-secret',
      },
      created_at: '',
      updated_at: '',
    };
    apiMocks.revealSNMPProfile
      .mockReturnValueOnce(
        new Promise<SNMPProfile>((resolve) => {
          resolveFirstProfile = resolve;
        }),
      )
      .mockReturnValueOnce(
        new Promise<SNMPProfile>((resolve) => {
          resolveSecondProfile = resolve;
        }),
      );
    const { result } = renderEditor();

    let firstApplyPromise: Promise<void> | undefined;
    let secondApplyPromise: Promise<void> | undefined;
    act(() => {
      firstApplyPromise = result.current.applyProfile('profile-1');
      secondApplyPromise = result.current.applyProfile('profile-2');
    });

    await act(async () => {
      resolveSecondProfile(secondProfile);
      await secondApplyPromise;
    });
    await act(async () => {
      resolveFirstProfile(firstProfile);
      await firstApplyPromise;
    });

    expect(result.current.form.snmp).toMatchObject({
      version: '3',
      username: 'second-user',
      authPassword: 'second-auth-secret',
      privPassword: 'second-priv-secret',
    });
  });

  it('clears the saved indicator timeout on unmount after a successful save', async () => {
    vi.useFakeTimers();
    const clearTimeoutSpy = vi.spyOn(window, 'clearTimeout');
    try {
      const { result, unmount } = renderEditor();

      await act(async () => {
        await result.current.handleEditSave(submitEvent());
      });

      expect(result.current.editSaved).toBe(true);

      unmount();

      expect(clearTimeoutSpy).toHaveBeenCalled();
    } finally {
      clearTimeoutSpy.mockRestore();
      vi.useRealTimers();
    }
  });

  it('ignores in-flight save resolution after unmount without calling onDeviceUpdated or scheduling timers', async () => {
    vi.useFakeTimers();
    const setTimeoutSpy = vi.spyOn(window, 'setTimeout');
    try {
      const pendingSave = deferred<Device>();
      const onDeviceUpdated = vi.fn();
      apiMocks.updateDevice.mockReturnValueOnce(pendingSave.promise);
      const { result, unmount } = renderEditor({ onDeviceUpdated });

      let savePromise: Promise<void> | undefined;
      act(() => {
        savePromise = result.current.handleEditSave(submitEvent());
      });

      unmount();
      setTimeoutSpy.mockClear();

      await act(async () => {
        pendingSave.resolve(mockDevice({ notes: 'late' }));
        await savePromise;
      });

      expect(onDeviceUpdated).not.toHaveBeenCalled();
      expect(setTimeoutSpy).not.toHaveBeenCalled();
    } finally {
      setTimeoutSpy.mockRestore();
      vi.useRealTimers();
    }
  });

  it('prevents double-submit while a save is already in flight', async () => {
    const pendingSave = deferred<Device>();
    apiMocks.updateDevice.mockReturnValueOnce(pendingSave.promise);
    const { result } = renderEditor();

    let firstPromise: Promise<void> | undefined;
    let secondPromise: Promise<void> | undefined;
    act(() => {
      firstPromise = result.current.handleEditSave(submitEvent());
      secondPromise = result.current.handleEditSave(submitEvent());
    });

    expect(apiMocks.updateDevice).toHaveBeenCalledTimes(1);

    await act(async () => {
      pendingSave.resolve(mockDevice());
      await Promise.all([firstPromise, secondPromise]);
    });
  });

  it('applies revealed SNMP profile even when a WS config update arrives mid-reveal for the same device', async () => {
    const reveal = deferred<SNMPProfile>();
    apiMocks.revealSNMPProfile.mockReturnValueOnce(reveal.promise);
    const { result, rerender } = renderEditor({
      device: mockDevice({ id: 'dev-1', notes: null }),
    });

    let applyPromise: Promise<void> | undefined;
    act(() => {
      applyPromise = result.current.applyProfile('profile-1');
    });

    rerender({
      device: mockDevice({ id: 'dev-1', notes: 'Updated externally' }),
      readOnly: false,
      isVirtual: undefined,
      mapContext: undefined,
      onDeviceUpdated: vi.fn(),
    });

    await act(async () => {
      reveal.resolve({
        id: 'profile-1',
        name: 'Core v3',
        description: '',
        snmp: {
          version: '3',
          username: 'snmp-user',
          security_level: 'authPriv',
          auth_protocol: 'SHA',
          auth_password: 'auth-secret',
          priv_protocol: 'AES',
          priv_password: 'priv-secret',
        },
        created_at: '',
        updated_at: '',
      });
      await applyPromise;
    });

    expect(result.current.form.snmp.username).toBe('snmp-user');
    expect(result.current.form.snmp.authPassword).toBe('auth-secret');
  });

  it('treats blank IP as valid for virtual devices in validateIPField', () => {
    const virtualEditor = renderEditor({
      device: mockDevice({ device_type: 'virtual', ip: '' }),
      isVirtual: true,
    });
    expect(virtualEditor.result.current.validateIPField('')).toBeNull();
    expect(virtualEditor.result.current.validateIPField('   ')).toBeNull();
    expect(virtualEditor.result.current.validateIPField('not valid!!')).toBe(
      'Invalid IP address or hostname',
    );

    const physicalEditor = renderEditor({ device: mockDevice(), isVirtual: false });
    expect(physicalEditor.result.current.validateIPField('')).toBe(
      'IP address or hostname is required',
    );
  });
});
