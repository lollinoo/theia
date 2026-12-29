/**
 * Exercises device polling section device configuration behavior so refactors preserve the documented contract.
 */
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ServerError, ValidationError } from '../../api/errors';
import type { Device } from '../../types/api';
import { DevicePollingSection } from './DevicePollingSection';

vi.mock('../../api/client', () => ({
  updateDevice: vi.fn().mockResolvedValue({}),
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

beforeEach(() => {
  vi.clearAllMocks();
});

describe('DevicePollingSection', () => {
  it('renders default cadence context from device poll class', () => {
    render(<DevicePollingSection device={mockDevice()} onDeviceUpdated={vi.fn()} />);

    expect(screen.getByText('Polling Override')).toBeInTheDocument();
    expect(screen.getByText('Default cadence: every 30s (core class)')).toBeInTheDocument();
    expect(screen.getByDisplayValue('Use device default')).toBeInTheDocument();
  });

  it('debounces a custom override save and shows Saved', async () => {
    vi.useFakeTimers();
    try {
      const { updateDevice } = await import('../../api/client');
      const onDeviceUpdated = vi.fn();
      (updateDevice as ReturnType<typeof vi.fn>).mockResolvedValueOnce(
        mockDevice({ poll_interval_override: 123 }),
      );

      render(<DevicePollingSection device={mockDevice()} onDeviceUpdated={onDeviceUpdated} />);

      fireEvent.change(screen.getByDisplayValue('Use device default'), {
        target: { value: 'custom' },
      });
      fireEvent.change(screen.getByPlaceholderText('Seconds (5-3600)'), {
        target: { value: '123' },
      });

      expect(updateDevice).not.toHaveBeenCalled();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      expect(updateDevice).toHaveBeenCalledWith('dev-1', { poll_interval_override: 123 });
      expect(onDeviceUpdated).toHaveBeenCalledWith(mockDevice({ poll_interval_override: 123 }));

      const pollingHeader = screen.getByText('Polling Override').parentElement;
      expect(pollingHeader).not.toBeNull();
      expect(within(pollingHeader as HTMLElement).getByText('Saved').className).toContain(
        'opacity-100',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('blocks invalid custom overrides before updateDevice', async () => {
    const { updateDevice } = await import('../../api/client');

    render(<DevicePollingSection device={mockDevice()} onDeviceUpdated={vi.fn()} />);

    fireEvent.change(screen.getByDisplayValue('Use device default'), {
      target: { value: 'custom' },
    });
    fireEvent.change(screen.getByPlaceholderText('Seconds (5-3600)'), {
      target: { value: '3601' },
    });

    expect(
      screen.getByText('Polling override must be an integer between 5 and 3600 seconds'),
    ).toBeInTheDocument();
    expect(updateDevice).not.toHaveBeenCalled();
  });

  it('cancels pending cadence save when continuous polling is suspended', async () => {
    vi.useFakeTimers();
    try {
      const { updateDevice } = await import('../../api/client');
      (updateDevice as ReturnType<typeof vi.fn>).mockResolvedValue(
        mockDevice({ polling_enabled: false }),
      );

      render(<DevicePollingSection device={mockDevice()} onDeviceUpdated={vi.fn()} />);

      fireEvent.change(screen.getByDisplayValue('Use device default'), { target: { value: '30' } });
      fireEvent.click(screen.getByRole('switch', { name: 'Continuous Polling' }));

      expect(updateDevice).toHaveBeenCalledTimes(1);
      expect(updateDevice).toHaveBeenCalledWith('dev-1', { polling_enabled: false });

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      expect(updateDevice).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it('cancels a pending cadence save when custom polling is selected', async () => {
    vi.useFakeTimers();
    try {
      const { updateDevice } = await import('../../api/client');
      const onDeviceUpdated = vi.fn();

      render(<DevicePollingSection device={mockDevice()} onDeviceUpdated={onDeviceUpdated} />);

      fireEvent.change(screen.getByDisplayValue('Use device default'), { target: { value: '30' } });
      fireEvent.change(screen.getByDisplayValue('30 seconds'), { target: { value: 'custom' } });

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      expect(updateDevice).not.toHaveBeenCalled();
      expect(onDeviceUpdated).not.toHaveBeenCalled();
      expect(screen.getByPlaceholderText('Seconds (5-3600)')).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('cancels a pending cadence save when the section becomes read-only', async () => {
    vi.useFakeTimers();
    try {
      const { updateDevice } = await import('../../api/client');
      const view = render(
        <DevicePollingSection device={mockDevice()} readOnly={false} onDeviceUpdated={vi.fn()} />,
      );

      fireEvent.change(screen.getByDisplayValue('Use device default'), { target: { value: '30' } });

      view.rerender(
        <DevicePollingSection device={mockDevice()} readOnly={true} onDeviceUpdated={vi.fn()} />,
      );

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      expect(updateDevice).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });

  it('cancels a pending cadence save when switching devices', async () => {
    vi.useFakeTimers();
    try {
      const { updateDevice } = await import('../../api/client');
      const view = render(<DevicePollingSection device={mockDevice()} onDeviceUpdated={vi.fn()} />);

      fireEvent.change(screen.getByDisplayValue('Use device default'), { target: { value: '30' } });

      view.rerender(
        <DevicePollingSection
          device={mockDevice({ id: 'dev-2', hostname: 'router-02' })}
          onDeviceUpdated={vi.fn()}
        />,
      );

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      expect(updateDevice).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });

  it('ignores an in-flight cadence save resolution after switching devices', async () => {
    vi.useFakeTimers();
    try {
      const { updateDevice } = await import('../../api/client');
      const onFirstDeviceUpdated = vi.fn();
      const onSecondDeviceUpdated = vi.fn();
      let resolveUpdate: (updated: Device) => void = () => {};
      let updatePromise: Promise<Device> | undefined;
      (updateDevice as ReturnType<typeof vi.fn>).mockImplementationOnce(() => {
        updatePromise = new Promise<Device>((resolve) => {
          resolveUpdate = resolve;
        });
        return updatePromise;
      });

      const view = render(
        <DevicePollingSection
          device={mockDevice({ id: 'dev-1', hostname: 'router-01' })}
          onDeviceUpdated={onFirstDeviceUpdated}
        />,
      );

      fireEvent.change(screen.getByDisplayValue('Use device default'), { target: { value: '30' } });

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      view.rerender(
        <DevicePollingSection
          device={mockDevice({ id: 'dev-2', hostname: 'router-02' })}
          onDeviceUpdated={onSecondDeviceUpdated}
        />,
      );

      await act(async () => {
        resolveUpdate(mockDevice({ id: 'dev-1', poll_interval_override: 30 }));
        await updatePromise;
      });

      expect(onFirstDeviceUpdated).not.toHaveBeenCalled();
      expect(onSecondDeviceUpdated).not.toHaveBeenCalled();
      const pollingHeader = screen.getByText('Polling Override').parentElement;
      expect(pollingHeader).not.toBeNull();
      expect(within(pollingHeader as HTMLElement).getByText('Saved').className).toContain(
        'opacity-0',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('ignores an in-flight cadence save resolution when custom polling is selected', async () => {
    vi.useFakeTimers();
    try {
      const { updateDevice } = await import('../../api/client');
      const onDeviceUpdated = vi.fn();
      let resolveUpdate: (updated: Device) => void = () => {};
      let updatePromise: Promise<Device> | undefined;
      (updateDevice as ReturnType<typeof vi.fn>).mockImplementationOnce(() => {
        updatePromise = new Promise<Device>((resolve) => {
          resolveUpdate = resolve;
        });
        return updatePromise;
      });

      render(<DevicePollingSection device={mockDevice()} onDeviceUpdated={onDeviceUpdated} />);

      fireEvent.change(screen.getByDisplayValue('Use device default'), { target: { value: '30' } });

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      expect(updateDevice).toHaveBeenCalledWith('dev-1', { poll_interval_override: 30 });

      fireEvent.change(screen.getByDisplayValue('30 seconds'), { target: { value: 'custom' } });

      await act(async () => {
        resolveUpdate(mockDevice({ poll_interval_override: 30 }));
        await updatePromise;
      });

      expect(onDeviceUpdated).not.toHaveBeenCalled();
      expect(screen.getByPlaceholderText('Seconds (5-3600)')).toBeInTheDocument();
      const pollingHeader = screen.getByText('Polling Override').parentElement;
      expect(pollingHeader).not.toBeNull();
      expect(within(pollingHeader as HTMLElement).getByText('Saved').className).toContain(
        'opacity-0',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('ignores an in-flight cadence save resolution while a newer cadence save is debounced', async () => {
    vi.useFakeTimers();
    try {
      const { updateDevice } = await import('../../api/client');
      const onDeviceUpdated = vi.fn();
      let resolveFirstUpdate: (updated: Device) => void = () => {};
      let firstUpdatePromise: Promise<Device> | undefined;
      (updateDevice as ReturnType<typeof vi.fn>).mockImplementationOnce(() => {
        firstUpdatePromise = new Promise<Device>((resolve) => {
          resolveFirstUpdate = resolve;
        });
        return firstUpdatePromise;
      });

      render(<DevicePollingSection device={mockDevice()} onDeviceUpdated={onDeviceUpdated} />);

      fireEvent.change(screen.getByDisplayValue('Use device default'), { target: { value: '30' } });

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      expect(updateDevice).toHaveBeenCalledWith('dev-1', { poll_interval_override: 30 });

      fireEvent.change(screen.getByDisplayValue('30 seconds'), { target: { value: '60' } });

      await act(async () => {
        resolveFirstUpdate(mockDevice({ poll_interval_override: 30 }));
        await firstUpdatePromise;
      });

      expect(onDeviceUpdated).not.toHaveBeenCalled();
      const pollingHeader = screen.getByText('Polling Override').parentElement;
      expect(pollingHeader).not.toBeNull();
      expect(within(pollingHeader as HTMLElement).getByText('Saved').className).toContain(
        'opacity-0',
      );

      (updateDevice as ReturnType<typeof vi.fn>).mockResolvedValueOnce(
        mockDevice({ poll_interval_override: 60 }),
      );

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      expect(updateDevice).toHaveBeenCalledWith('dev-1', { poll_interval_override: 60 });
      expect(onDeviceUpdated).toHaveBeenCalledTimes(1);
      expect(onDeviceUpdated).toHaveBeenCalledWith(mockDevice({ poll_interval_override: 60 }));
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps custom validation errors when a stale in-flight cadence save resolves', async () => {
    vi.useFakeTimers();
    try {
      const { updateDevice } = await import('../../api/client');
      const onDeviceUpdated = vi.fn();
      let resolveUpdate: (updated: Device) => void = () => {};
      let updatePromise: Promise<Device> | undefined;
      (updateDevice as ReturnType<typeof vi.fn>).mockImplementationOnce(() => {
        updatePromise = new Promise<Device>((resolve) => {
          resolveUpdate = resolve;
        });
        return updatePromise;
      });

      render(<DevicePollingSection device={mockDevice()} onDeviceUpdated={onDeviceUpdated} />);

      fireEvent.change(screen.getByDisplayValue('Use device default'), { target: { value: '30' } });

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      fireEvent.change(screen.getByDisplayValue('30 seconds'), { target: { value: 'custom' } });
      fireEvent.change(screen.getByPlaceholderText('Seconds (5-3600)'), {
        target: { value: '3601' },
      });

      expect(
        screen.getByText('Polling override must be an integer between 5 and 3600 seconds'),
      ).toBeInTheDocument();

      await act(async () => {
        resolveUpdate(mockDevice({ poll_interval_override: 30 }));
        await updatePromise;
      });

      expect(onDeviceUpdated).not.toHaveBeenCalled();
      expect(
        screen.getByText('Polling override must be an integer between 5 and 3600 seconds'),
      ).toBeInTheDocument();
      const pollingHeader = screen.getByText('Polling Override').parentElement;
      expect(pollingHeader).not.toBeNull();
      expect(within(pollingHeader as HTMLElement).getByText('Saved').className).toContain(
        'opacity-0',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('ignores an in-flight polling enabled rejection after switching devices', async () => {
    const { updateDevice } = await import('../../api/client');
    let rejectUpdate: (error: Error) => void = () => {};
    let updatePromise: Promise<Device> | undefined;
    (updateDevice as ReturnType<typeof vi.fn>).mockImplementationOnce(() => {
      updatePromise = new Promise<Device>((_resolve, reject) => {
        rejectUpdate = reject;
      });
      return updatePromise;
    });

    const view = render(
      <DevicePollingSection
        device={mockDevice({ id: 'dev-1', hostname: 'router-01' })}
        onDeviceUpdated={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('switch', { name: 'Continuous Polling' }));

    view.rerender(
      <DevicePollingSection
        device={mockDevice({ id: 'dev-2', hostname: 'router-02' })}
        onDeviceUpdated={vi.fn()}
      />,
    );

    await act(async () => {
      rejectUpdate(new ValidationError('Stale polling failure'));
      await updatePromise?.catch(() => undefined);
    });

    expect(screen.queryByText('Stale polling failure')).not.toBeInTheDocument();
  });

  it('shows typed backend errors on polling saves', async () => {
    vi.useFakeTimers();
    try {
      const { updateDevice } = await import('../../api/client');
      (updateDevice as ReturnType<typeof vi.fn>).mockRejectedValueOnce(
        new ValidationError('Polling override is invalid'),
      );

      render(<DevicePollingSection device={mockDevice()} onDeviceUpdated={vi.fn()} />);

      fireEvent.change(screen.getByDisplayValue('Use device default'), { target: { value: '30' } });

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      expect(screen.getByText('Polling override is invalid')).toBeInTheDocument();

      (updateDevice as ReturnType<typeof vi.fn>).mockRejectedValueOnce(
        new ServerError('internal error, ref: poll001', 'poll001'),
      );

      fireEvent.change(screen.getByDisplayValue('30 seconds'), { target: { value: '60' } });

      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      expect(screen.getByText('internal error, ref: poll001')).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('locks rapid continuous polling toggle clicks while a save is in flight', async () => {
    const { updateDevice } = await import('../../api/client');
    let resolveToggle: (updated: Device) => void = () => {};
    (updateDevice as ReturnType<typeof vi.fn>).mockImplementationOnce(
      () =>
        new Promise<Device>((resolve) => {
          resolveToggle = resolve;
        }),
    );

    render(<DevicePollingSection device={mockDevice()} onDeviceUpdated={vi.fn()} />);

    const toggle = screen.getByRole('switch', { name: 'Continuous Polling' });
    fireEvent.click(toggle);
    expect(toggle).toBeDisabled();
    fireEvent.click(toggle);

    expect(updateDevice).toHaveBeenCalledTimes(1);

    await act(async () => {
      resolveToggle(mockDevice({ polling_enabled: false }));
    });

    expect(toggle).not.toBeDisabled();
  });

  it('clears saved indicator timer on unmount after a successful polling save', async () => {
    vi.useFakeTimers();
    const clearTimeoutSpy = vi.spyOn(window, 'clearTimeout');
    try {
      const { updateDevice } = await import('../../api/client');
      (updateDevice as ReturnType<typeof vi.fn>).mockResolvedValueOnce(
        mockDevice({ poll_interval_override: 30 }),
      );

      const { unmount } = render(
        <DevicePollingSection device={mockDevice()} onDeviceUpdated={vi.fn()} />,
      );

      fireEvent.change(screen.getByDisplayValue('Use device default'), { target: { value: '30' } });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      clearTimeoutSpy.mockClear();
      unmount();

      expect(clearTimeoutSpy).toHaveBeenCalled();
    } finally {
      clearTimeoutSpy.mockRestore();
      vi.useRealTimers();
    }
  });

  it('ignores in-flight polling save resolution after unmount without scheduling timers', async () => {
    vi.useFakeTimers();
    const setTimeoutSpy = vi.spyOn(window, 'setTimeout');
    try {
      const { updateDevice } = await import('../../api/client');
      const onDeviceUpdated = vi.fn();
      let resolveSave: (updated: Device) => void = () => {};
      (updateDevice as ReturnType<typeof vi.fn>).mockImplementationOnce(
        () =>
          new Promise<Device>((resolve) => {
            resolveSave = resolve;
          }),
      );

      const { unmount } = render(
        <DevicePollingSection device={mockDevice()} onDeviceUpdated={onDeviceUpdated} />,
      );

      fireEvent.change(screen.getByDisplayValue('Use device default'), { target: { value: '30' } });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });

      unmount();
      setTimeoutSpy.mockClear();

      await act(async () => {
        resolveSave(mockDevice({ poll_interval_override: 30 }));
      });

      expect(onDeviceUpdated).not.toHaveBeenCalled();
      expect(setTimeoutSpy).not.toHaveBeenCalled();
    } finally {
      setTimeoutSpy.mockRestore();
      vi.useRealTimers();
    }
  });
});
