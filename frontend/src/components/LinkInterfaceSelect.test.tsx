/**
 * Exercises shared LinkInterfaceSelect rendering and speed formatting behavior.
 */
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { InterfaceInfo } from '../types/api';
import { formatSpeed, InterfaceSelect } from './LinkInterfaceSelect';

function mockIface(overrides: Partial<InterfaceInfo> = {}): InterfaceInfo {
  return {
    if_name: 'ether1',
    if_descr: 'Uplink',
    speed: 1_000_000_000,
    oper_status: 'up',
    admin_status: 'up',
    in_use: false,
    ...overrides,
  };
}

describe('formatSpeed', () => {
  it('formats bps across G, M, K, and raw units', () => {
    expect(formatSpeed(0)).toBe('');
    expect(formatSpeed(-10)).toBe('');
    expect(formatSpeed(500)).toBe('500');
    expect(formatSpeed(10_000)).toBe('10K');
    expect(formatSpeed(100_000_000)).toBe('100M');
    expect(formatSpeed(10_000_000_000)).toBe('10G');
  });
});

describe('InterfaceSelect', () => {
  it('renders loading placeholder and disables the select while loading', () => {
    render(
      <InterfaceSelect
        label="Port"
        interfaces={[]}
        value=""
        onChange={vi.fn()}
        loading
        placeholder="No ports available yet"
      />,
    );

    const select = screen.getByRole('combobox', { name: 'Port' });
    expect(select).toBeDisabled();
    expect(screen.getByRole('option', { name: 'Loading ports...' })).toBeInTheDocument();
  });

  it('surfaces fetch error text and disables selection when error is present', () => {
    render(
      <InterfaceSelect
        label="Source Port"
        interfaces={[]}
        value=""
        onChange={vi.fn()}
        error="SNMP inventory unavailable"
      />,
    );

    expect(screen.getByRole('combobox', { name: 'Source Port' })).toBeDisabled();
    expect(screen.getByRole('alert')).toHaveTextContent('SNMP inventory unavailable');
  });

  it('groups up and down interfaces with separator and emits selection changes', () => {
    const onChange = vi.fn();
    render(
      <InterfaceSelect
        label="Port"
        interfaces={[
          mockIface({ if_name: 'ether2', oper_status: 'down', speed: 100_000_000 }),
          mockIface({ if_name: 'ether1', oper_status: 'up', in_use: true, in_use_by: 'core-2' }),
        ]}
        value=""
        onChange={onChange}
      />,
    );

    const select = screen.getByRole('combobox', { name: 'Port' });
    expect(select).toBeEnabled();
    expect(screen.getByRole('option', { name: /ether1.*1G.*up.*in use by core-2/ })).toBeVisible();
    expect(screen.getByRole('option', { name: /── down ──/ })).toBeDisabled();
    expect(screen.getByRole('option', { name: /ether2.*100M.*down/ })).toBeVisible();

    fireEvent.change(select, { target: { value: 'ether1' } });
    expect(onChange).toHaveBeenCalledWith('ether1');
  });
});
