/**
 * Exercises search overlay component behavior so refactors preserve the documented contract.
 */
import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Device } from '../types/api';
import SearchOverlay from './SearchOverlay';

function mockDevice(overrides: Partial<Device> = {}): Device {
  return {
    id: 'dev-1',
    hostname: 'core-router-01',
    ip: '10.0.0.1',
    addresses: [],
    probe_ports: null,
    device_type: 'router',
    poll_class: 'core',
    poll_interval_override: null,
    polling_enabled: true,
    status: 'up',
    sys_name: 'core-rtr',
    sys_descr: 'RouterOS',
    hardware_model: 'CCR2004',
    vendor: 'mikrotik',
    managed: true,
    interfaces: [],
    area_ids: [],
    backup_supported: true,
    metrics_source: 'snmp',
    prometheus_label_name: '',
    prometheus_label_value: '',
    ...overrides,
  };
}

describe('SearchOverlay', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('sits below the navigation pill instead of overlapping it', () => {
    render(<SearchOverlay devices={[]} onSelectDevice={() => undefined} />);

    const overlay = screen.getByTestId('search-overlay');
    expect(overlay.className).toContain('top-20');
    expect(overlay.className).not.toContain('top-14');
  });

  it('shows Searching... during the debounce window instead of flashing No devices found', () => {
    vi.useFakeTimers();
    const onSelectDevice = vi.fn();
    const devices = [
      mockDevice({ id: 'dev-1', hostname: 'core-router-01', sys_name: 'core-rtr', ip: '10.0.0.1' }),
      mockDevice({
        id: 'dev-2',
        hostname: 'edge-switch-02',
        sys_name: 'edge-sw',
        ip: '10.0.0.2',
      }),
    ];

    render(<SearchOverlay devices={devices} onSelectDevice={onSelectDevice} />);

    const input = screen.getByPlaceholderText('Search devices...');
    fireEvent.change(input, { target: { value: 'core' } });

    // Immediately after typing: show Searching..., NOT "No devices found".
    expect(screen.getByText('Searching...')).toBeInTheDocument();
    expect(screen.queryByText('No devices found')).not.toBeInTheDocument();

    // Pressing Enter during debounce must not select anything prematurely.
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onSelectDevice).not.toHaveBeenCalled();

    // After 150ms debounce, matching results appear and Enter selects the first match.
    act(() => {
      vi.advanceTimersByTime(150);
    });
    expect(screen.queryByText('Searching...')).not.toBeInTheDocument();
    expect(screen.getByText('core-rtr')).toBeInTheDocument();

    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onSelectDevice).toHaveBeenCalledWith('dev-1');
    expect(input).toHaveValue('');
  });

  it('shows No devices found only after debounce completes with zero matches and clears on Escape', () => {
    vi.useFakeTimers();
    render(
      <SearchOverlay
        devices={[mockDevice({ id: 'dev-1', hostname: 'core-router-01', ip: '10.0.0.1' })]}
        onSelectDevice={vi.fn()}
      />,
    );

    const input = screen.getByPlaceholderText('Search devices...');
    fireEvent.change(input, { target: { value: 'nonexistent' } });
    expect(screen.getByText('Searching...')).toBeInTheDocument();
    expect(screen.queryByText('No devices found')).not.toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(150);
    });
    expect(screen.getByText('No devices found')).toBeInTheDocument();

    fireEvent.keyDown(input, { key: 'Escape' });
    expect(input).toHaveValue('');
    expect(screen.queryByText('No devices found')).not.toBeInTheDocument();
  });
});
