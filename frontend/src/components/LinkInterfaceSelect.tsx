/**
 * Shared interface selector and speed formatter used by link create and link details panels.
 */
import { useId } from 'react';
import type { InterfaceInfo } from '../types/api';

/** Formats interface speed in bits per second as a compact port option label (e.g. "1G", "100M"). */
export function formatSpeed(bps: number): string {
  if (bps <= 0) return '';
  if (bps >= 1_000_000_000) return `${(bps / 1_000_000_000).toFixed(0)}G`;
  if (bps >= 1_000_000) return `${(bps / 1_000_000).toFixed(0)}M`;
  if (bps >= 1_000) return `${(bps / 1_000).toFixed(0)}K`;
  return `${bps}`;
}

/** Props for the shared link endpoint interface selector. */
export interface InterfaceSelectProps {
  label: string;
  interfaces: InterfaceInfo[];
  value: string;
  onChange: (value: string) => void;
  loading?: boolean;
  error?: string | null;
  placeholder?: string;
  disabled?: boolean;
}

/** Renders a labeled port dropdown grouped by operational status with loading and error states. */
export function InterfaceSelect({
  label,
  interfaces,
  value,
  onChange,
  loading = false,
  error = null,
  placeholder = 'Select port...',
  disabled = false,
}: InterfaceSelectProps) {
  const selectId = useId();
  const upInterfaces: InterfaceInfo[] = [];
  const downInterfaces: InterfaceInfo[] = [];
  for (const iface of interfaces) {
    if (iface.oper_status === 'up') {
      upInterfaces.push(iface);
    } else {
      downInterfaces.push(iface);
    }
  }

  const effectivePlaceholder = loading
    ? 'Loading ports...'
    : error
      ? 'Unable to load ports'
      : placeholder;
  const isDisabled = disabled || loading || interfaces.length === 0;

  return (
    <div className="space-y-1.5">
      <label
        htmlFor={selectId}
        className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary"
      >
        {label}
      </label>
      <select
        id={selectId}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        disabled={isDisabled}
        aria-busy={loading}
        className="w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:cursor-not-allowed disabled:opacity-50"
      >
        <option value="">{effectivePlaceholder}</option>
        {upInterfaces.map((iface) => {
          const speed = formatSpeed(iface.speed);
          return (
            <option key={iface.if_name} value={iface.if_name}>
              {iface.if_name}
              {speed ? `  ${speed}` : ''}
              {'  '}up
              {iface.in_use ? `  (in use${iface.in_use_by ? ` by ${iface.in_use_by}` : ''})` : ''}
            </option>
          );
        })}
        {downInterfaces.length > 0 && upInterfaces.length > 0 && (
          <option disabled value="">
            ── down ──
          </option>
        )}
        {downInterfaces.map((iface) => {
          const speed = formatSpeed(iface.speed);
          return (
            <option
              key={iface.if_name}
              value={iface.if_name}
              style={{ color: 'var(--nt-on-bg-muted)' }}
            >
              {iface.if_name}
              {speed ? `  ${speed}` : ''}
              {'  '}down
              {iface.in_use ? `  (in use${iface.in_use_by ? ` by ${iface.in_use_by}` : ''})` : ''}
            </option>
          );
        })}
      </select>
      {error && !loading && (
        <p role="alert" className="text-xs text-status-down">
          {error}
        </p>
      )}
    </div>
  );
}
