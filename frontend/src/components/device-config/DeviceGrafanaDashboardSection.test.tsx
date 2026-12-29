/**
 * Exercises device Grafana dashboard section device configuration behavior so refactors preserve the documented contract.
 */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Device, GrafanaDashboardConfig } from '../../types/api';
import { DeviceGrafanaDashboardSection } from './DeviceGrafanaDashboardSection';

vi.mock('../../api/client', () => ({
  fetchGrafanaDashboardConfig: vi.fn().mockResolvedValue({
    profiles: [
      {
        id: 'grafana-profile-1',
        name: 'RouterBoard shared',
        url_template: 'https://grafana.example/d/router?var-device={{hostname}}',
        variable_source: 'hostname',
      },
    ],
    default_profile_id: '',
    device_overrides: {},
  }),
  fetchSettings: vi.fn().mockResolvedValue({}),
  saveDeviceGrafanaDashboardOverride: vi.fn().mockResolvedValue({
    profiles: [
      {
        id: 'grafana-profile-1',
        name: 'RouterBoard shared',
        url_template: 'https://grafana.example/d/router?var-device={{hostname}}',
        variable_source: 'hostname',
      },
    ],
    default_profile_id: '',
    device_overrides: {},
  }),
}));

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

function mockGrafanaConfig(): GrafanaDashboardConfig {
  return {
    profiles: [
      {
        id: 'grafana-profile-1',
        name: 'RouterBoard shared',
        url_template: 'https://grafana.example/d/router?var-device={{hostname}}',
        variable_source: 'hostname',
      },
    ],
    default_profile_id: '',
    device_overrides: {},
  };
}

function createDeferredSave() {
  let resolve: (value: GrafanaDashboardConfig) => void;
  const promise = new Promise<GrafanaDashboardConfig>((promiseResolve) => {
    resolve = promiseResolve;
  });
  return {
    promise,
    resolve: () => resolve(mockGrafanaConfig()),
  };
}

async function waitForLoadedProfileSelect(): Promise<HTMLSelectElement> {
  let select: HTMLSelectElement | null = null;

  await waitFor(() => {
    select = screen.getByRole('combobox', {
      name: /dashboard profile/i,
    }) as HTMLSelectElement;
    expect(Array.from(select.options).some((option) => option.value === 'grafana-profile-1')).toBe(
      true,
    );
  });

  if (!select) {
    throw new Error('Dashboard profile select did not render');
  }

  return select;
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe('DeviceGrafanaDashboardSection', () => {
  it('initializes from device override before legacy settings fallback', async () => {
    const { fetchGrafanaDashboardConfig, fetchSettings } = await import('../../api/client');
    (fetchSettings as ReturnType<typeof vi.fn>).mockResolvedValueOnce({
      'grafana_dashboard_url:dev-1': 'https://legacy.example/d/router',
    });
    (fetchGrafanaDashboardConfig as ReturnType<typeof vi.fn>).mockResolvedValueOnce({
      profiles: [
        {
          id: 'grafana-profile-1',
          name: 'RouterBoard shared',
          url_template: 'https://grafana.example/d/router?var-device={{hostname}}',
          variable_source: 'hostname',
        },
      ],
      default_profile_id: '',
      device_overrides: {
        'dev-1': {
          profile_id: 'grafana-profile-1',
          custom_url: 'https://override.example/d/router',
        },
      },
    });

    render(<DeviceGrafanaDashboardSection device={mockDevice()} />);

    expect(screen.getByText('Grafana Dashboard')).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByPlaceholderText('Optional custom URL override')).toHaveValue(
        'https://override.example/d/router',
      );
    });
    expect(screen.getByRole('combobox', { name: /dashboard profile/i })).toHaveValue(
      'grafana-profile-1',
    );
  });

  it('debounces valid URL saves with the selected profile and shows Saved', async () => {
    const { saveDeviceGrafanaDashboardOverride } = await import('../../api/client');
    const onSettingsChange = vi.fn();

    render(
      <DeviceGrafanaDashboardSection device={mockDevice()} onSettingsChange={onSettingsChange} />,
    );

    const profileSelect = await waitForLoadedProfileSelect();

    vi.useFakeTimers();
    try {
      fireEvent.change(profileSelect, {
        target: { value: 'grafana-profile-1' },
      });
      fireEvent.change(screen.getByPlaceholderText('Optional custom URL override'), {
        target: { value: 'https://grafana.example/d/router-overview' },
      });

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      expect(saveDeviceGrafanaDashboardOverride).toHaveBeenLastCalledWith('dev-1', {
        profile_id: 'grafana-profile-1',
        custom_url: 'https://grafana.example/d/router-overview',
      });
      expect(onSettingsChange).toHaveBeenCalled();

      const grafanaHeader = screen.getByText('Grafana Dashboard').parentElement;
      expect(grafanaHeader).not.toBeNull();
      expect(within(grafanaHeader as HTMLElement).getByText('Saved').className).toContain(
        'opacity-100',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('cancels pending URL autosave when switching devices', async () => {
    const { saveDeviceGrafanaDashboardOverride } = await import('../../api/client');
    const { rerender } = render(<DeviceGrafanaDashboardSection device={mockDevice()} />);

    await waitFor(() => {
      expect(screen.getByPlaceholderText('Optional custom URL override')).toBeInTheDocument();
    });

    vi.useFakeTimers();
    try {
      fireEvent.change(screen.getByPlaceholderText('Optional custom URL override'), {
        target: { value: 'https://grafana.example/d/stale-router' },
      });

      rerender(
        <DeviceGrafanaDashboardSection
          device={mockDevice({ id: 'dev-2', hostname: 'router-02' })}
        />,
      );

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      expect(saveDeviceGrafanaDashboardOverride).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });

  it('cancels pending URL autosave when controls become read-only', async () => {
    const { saveDeviceGrafanaDashboardOverride } = await import('../../api/client');
    const { rerender } = render(<DeviceGrafanaDashboardSection device={mockDevice()} />);

    await waitFor(() => {
      expect(screen.getByPlaceholderText('Optional custom URL override')).toBeInTheDocument();
    });

    vi.useFakeTimers();
    try {
      fireEvent.change(screen.getByPlaceholderText('Optional custom URL override'), {
        target: { value: 'https://grafana.example/d/read-only-router' },
      });

      rerender(<DeviceGrafanaDashboardSection device={mockDevice()} readOnly />);

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      expect(saveDeviceGrafanaDashboardOverride).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });

  it('ignores an in-flight save after switching devices', async () => {
    const { saveDeviceGrafanaDashboardOverride } = await import('../../api/client');
    const onSettingsChange = vi.fn();
    const deferredSave = createDeferredSave();
    (saveDeviceGrafanaDashboardOverride as ReturnType<typeof vi.fn>).mockReturnValueOnce(
      deferredSave.promise,
    );
    const { rerender } = render(
      <DeviceGrafanaDashboardSection device={mockDevice()} onSettingsChange={onSettingsChange} />,
    );

    const profileSelect = await waitForLoadedProfileSelect();

    fireEvent.change(profileSelect, {
      target: { value: 'grafana-profile-1' },
    });
    expect(saveDeviceGrafanaDashboardOverride).toHaveBeenCalledWith('dev-1', {
      profile_id: 'grafana-profile-1',
      custom_url: '',
    });

    rerender(
      <DeviceGrafanaDashboardSection
        device={mockDevice({ id: 'dev-2', hostname: 'router-02' })}
        onSettingsChange={onSettingsChange}
      />,
    );

    await act(async () => {
      deferredSave.resolve();
    });

    expect(onSettingsChange).not.toHaveBeenCalled();
    const grafanaHeader = screen.getByText('Grafana Dashboard').parentElement;
    expect(grafanaHeader).not.toBeNull();
    expect(within(grafanaHeader as HTMLElement).getByText('Saved').className).toContain(
      'opacity-0',
    );
  });

  it('ignores an in-flight save after controls become read-only', async () => {
    const { saveDeviceGrafanaDashboardOverride } = await import('../../api/client');
    const onSettingsChange = vi.fn();
    const deferredSave = createDeferredSave();
    (saveDeviceGrafanaDashboardOverride as ReturnType<typeof vi.fn>).mockReturnValueOnce(
      deferredSave.promise,
    );
    const { rerender } = render(
      <DeviceGrafanaDashboardSection device={mockDevice()} onSettingsChange={onSettingsChange} />,
    );

    const profileSelect = await waitForLoadedProfileSelect();

    fireEvent.change(profileSelect, {
      target: { value: 'grafana-profile-1' },
    });
    expect(saveDeviceGrafanaDashboardOverride).toHaveBeenCalledWith('dev-1', {
      profile_id: 'grafana-profile-1',
      custom_url: '',
    });

    rerender(
      <DeviceGrafanaDashboardSection
        device={mockDevice()}
        readOnly
        onSettingsChange={onSettingsChange}
      />,
    );

    await act(async () => {
      deferredSave.resolve();
    });

    expect(onSettingsChange).not.toHaveBeenCalled();
    const grafanaHeader = screen.getByText('Grafana Dashboard').parentElement;
    expect(grafanaHeader).not.toBeNull();
    expect(within(grafanaHeader as HTMLElement).getByText('Saved').className).toContain(
      'opacity-0',
    );
  });

  it('ignores an in-flight save after becoming hidden for a virtual device without IP', async () => {
    const { saveDeviceGrafanaDashboardOverride } = await import('../../api/client');
    const onSettingsChange = vi.fn();
    const deferredSave = createDeferredSave();
    (saveDeviceGrafanaDashboardOverride as ReturnType<typeof vi.fn>).mockReturnValueOnce(
      deferredSave.promise,
    );
    const { rerender } = render(
      <DeviceGrafanaDashboardSection device={mockDevice()} onSettingsChange={onSettingsChange} />,
    );

    const profileSelect = await waitForLoadedProfileSelect();

    fireEvent.change(profileSelect, {
      target: { value: 'grafana-profile-1' },
    });
    expect(saveDeviceGrafanaDashboardOverride).toHaveBeenCalledWith('dev-1', {
      profile_id: 'grafana-profile-1',
      custom_url: '',
    });

    rerender(
      <DeviceGrafanaDashboardSection
        device={mockDevice({ device_type: 'virtual', ip: '' })}
        isVirtual
        onSettingsChange={onSettingsChange}
      />,
    );

    await act(async () => {
      deferredSave.resolve();
    });

    expect(onSettingsChange).not.toHaveBeenCalled();
    expect(screen.queryByText('Grafana Dashboard')).not.toBeInTheDocument();
  });

  it('hides virtual devices without IP and disables read-only controls', async () => {
    const { rerender } = render(
      <DeviceGrafanaDashboardSection
        device={mockDevice({ device_type: 'virtual', ip: '' })}
        isVirtual
      />,
    );

    expect(screen.queryByText('Grafana Dashboard')).not.toBeInTheDocument();

    rerender(<DeviceGrafanaDashboardSection device={mockDevice()} readOnly />);

    await act(async () => {
      await Promise.resolve();
    });

    expect(screen.getByRole('combobox', { name: /dashboard profile/i })).toBeDisabled();
    expect(screen.getByPlaceholderText('Optional custom URL override')).toBeDisabled();
  });

  it('surfaces inline error when saving Grafana dashboard override fails', async () => {
    const { saveDeviceGrafanaDashboardOverride } = await import('../../api/client');
    (saveDeviceGrafanaDashboardOverride as ReturnType<typeof vi.fn>).mockRejectedValueOnce(
      new Error('Grafana save rejected'),
    );

    render(<DeviceGrafanaDashboardSection device={mockDevice()} />);
    const profileSelect = await waitForLoadedProfileSelect();

    fireEvent.change(profileSelect, { target: { value: 'grafana-profile-1' } });

    expect(await screen.findByRole('alert')).toHaveTextContent('Grafana save rejected');
  });

  it('validates custom URL before saving when Dashboard Profile changes', async () => {
    const { saveDeviceGrafanaDashboardOverride } = await import('../../api/client');

    render(<DeviceGrafanaDashboardSection device={mockDevice()} />);
    const profileSelect = await waitForLoadedProfileSelect();

    fireEvent.change(screen.getByPlaceholderText('Optional custom URL override'), {
      target: { value: 'not-a-valid-url' },
    });
    expect(screen.getByRole('alert')).toHaveTextContent('URL must start with http:// or https://');

    fireEvent.change(profileSelect, { target: { value: 'grafana-profile-1' } });

    expect(saveDeviceGrafanaDashboardOverride).not.toHaveBeenCalled();
    expect(screen.getByRole('alert')).toHaveTextContent('URL must start with http:// or https://');
  });

  it('does not clobber user-edited URL when initial fetch resolves late', async () => {
    const { fetchGrafanaDashboardConfig, fetchSettings } = await import('../../api/client');
    let resolveSettings: (value: Record<string, string>) => void = () => {};
    let resolveConfig: (value: GrafanaDashboardConfig) => void = () => {};
    (fetchSettings as ReturnType<typeof vi.fn>).mockReturnValueOnce(
      new Promise<Record<string, string>>((resolve) => {
        resolveSettings = resolve;
      }),
    );
    (fetchGrafanaDashboardConfig as ReturnType<typeof vi.fn>).mockReturnValueOnce(
      new Promise<GrafanaDashboardConfig>((resolve) => {
        resolveConfig = resolve;
      }),
    );

    render(<DeviceGrafanaDashboardSection device={mockDevice()} />);

    const urlInput = screen.getByPlaceholderText('Optional custom URL override');
    fireEvent.change(urlInput, { target: { value: 'https://grafana.example/d/user-draft' } });

    await act(async () => {
      resolveSettings({ 'grafana_dashboard_url:dev-1': 'https://grafana.example/d/server-old' });
      resolveConfig(mockGrafanaConfig());
    });

    expect(urlInput).toHaveValue('https://grafana.example/d/user-draft');
  });

  it('ignores an earlier overlapping Grafana save that resolves after a newer save', async () => {
    const { saveDeviceGrafanaDashboardOverride } = await import('../../api/client');
    const firstSave = createDeferredSave();
    const secondSave = createDeferredSave();
    const onSettingsChange = vi.fn();
    (saveDeviceGrafanaDashboardOverride as ReturnType<typeof vi.fn>)
      .mockReturnValueOnce(firstSave.promise)
      .mockReturnValueOnce(secondSave.promise);

    render(
      <DeviceGrafanaDashboardSection device={mockDevice()} onSettingsChange={onSettingsChange} />,
    );
    const profileSelect = await waitForLoadedProfileSelect();

    fireEvent.change(profileSelect, { target: { value: 'grafana-profile-1' } });
    fireEvent.change(profileSelect, { target: { value: '' } });

    await act(async () => {
      secondSave.resolve();
    });
    expect(onSettingsChange).toHaveBeenCalledTimes(1);

    await act(async () => {
      firstSave.resolve();
    });
    expect(onSettingsChange).toHaveBeenCalledTimes(1);
  });
});
